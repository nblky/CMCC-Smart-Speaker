// SPDX-License-Identifier: GPL-2.0-only
/* Hardware inventory for a CMCC SL1 Wi-Fi RAM boot. */
#include <linux/bitfield.h>
#include <linux/clk.h>
#include <linux/init.h>
#include <linux/io.h>
#include <linux/iopoll.h>
#include <linux/mfd/syscon.h>
#include <linux/mutex.h>
#include <linux/of.h>
#include <linux/of_address.h>
#include <linux/platform_device.h>
#include <linux/pm_runtime.h>
#include <linux/proc_fs.h>
#include <linux/regmap.h>
#include <linux/seq_file.h>

#define SPM_CONN_PWR_CON		0x280
#define SPM_PWR_STATUS		0x60c
#define SPM_PWR_STATUS_2ND	0x610
#define SPM_CONN_STATUS		BIT(1)

#define SPM_POWERON_CONFIG_SET	0x000
#define SPM_REGWR_CFG_KEY	(0xb16 << 16)
#define SPM_REGWR_EN		BIT(0)
#define CONSYS_CHIP_ID		0x008
#define MT8167_CONSYS_ID	0x8167

#define PWRAP_WACS2_EN		0x98
#define PWRAP_WACS2_CMD		0xa0
#define PWRAP_WACS2_RDATA	0xa4
#define PWRAP_WACS2_VLDCLR	0xa8
#define WACS_INIT_DONE		BIT(21)
#define WACS_FSM		GENMASK(18, 16)
#define WACS_IDLE		0
#define WACS_WAIT_FOR_VALID_CLR	6
#define WACS_READ_DATA		GENMASK(15, 0)
#define MT6392_CID		0x100

static DEFINE_MUTEX(sl1_pmic_lock);

#ifdef SL1_ENABLE_SPM_REGWR
static int __init sl1_wifi_enable_spm_registers(void)
{
	struct regmap *spm;
	u32 before, after;
	int ret;

	if (!of_machine_is_compatible("cmcc,sl1"))
		return 0;

	spm = syscon_regmap_lookup_by_compatible("mediatek,mt8167-scpsys");
	if (IS_ERR(spm))
		return PTR_ERR(spm);

	ret = regmap_read(spm, SPM_POWERON_CONFIG_SET, &before);
	if (ret)
		return ret;

	/* Match the MT8167 BSP's SPM write-enable before SCPSYS probes. */
	if (!(before & SPM_REGWR_EN)) {
		ret = regmap_write(spm, SPM_POWERON_CONFIG_SET,
				   SPM_REGWR_CFG_KEY | SPM_REGWR_EN);
		if (ret)
			return ret;
	}

	ret = regmap_read(spm, SPM_POWERON_CONFIG_SET, &after);
	if (ret)
		return ret;

	pr_info("sl1-wifi: SPM register writes enable before=%u after=%u\n",
		!!(before & SPM_REGWR_EN), !!(after & SPM_REGWR_EN));
	return after & SPM_REGWR_EN ? 0 : -EIO;
}
postcore_initcall(sl1_wifi_enable_spm_registers);

static void sl1_connsys_release_power(void *data)
{
	pm_runtime_put_sync(data);
}

static ssize_t chip_id_show(struct device *dev, struct device_attribute *attr,
			    char *buf)
{
	void __iomem *control = dev_get_drvdata(dev);
	u32 chipid;
	int ret;

	ret = readl_poll_timeout(control + CONSYS_CHIP_ID, chipid,
				 chipid == MT8167_CONSYS_ID, 20000, 200000);
	if (ret)
		dev_warn(dev, "unexpected CONN chip ID %#x\n", chipid);

	return sysfs_emit(buf, "%#x\n", chipid);
}
static DEVICE_ATTR_ADMIN_RO(chip_id);

static int sl1_connsys_probe(struct platform_device *pdev)
{
	struct device *dev = &pdev->dev;
	void __iomem *control;
	int ret;

	control = devm_platform_ioremap_resource(pdev, 0);
	if (IS_ERR(control))
		return PTR_ERR(control);

	ret = devm_pm_runtime_enable(dev);
	if (ret)
		return ret;
	ret = pm_runtime_resume_and_get(dev);
	if (ret < 0)
		return dev_err_probe(dev, ret, "could not power CONN\n");

	ret = devm_add_action_or_reset(dev, sl1_connsys_release_power, dev);
	if (ret)
		return ret;

	platform_set_drvdata(pdev, control);
	dev_info(dev, "holding CONN power for diagnostics\n");
	return 0;
}

static struct attribute *sl1_connsys_attrs[] = {
	&dev_attr_chip_id.attr,
	NULL,
};
ATTRIBUTE_GROUPS(sl1_connsys);

static const struct of_device_id sl1_connsys_match[] = {
	{ .compatible = "cmcc,sl1-connsys-probe" },
	{ }
};

static struct platform_driver sl1_connsys_driver = {
	.probe = sl1_connsys_probe,
	.driver = {
		.name = "sl1-connsys-probe",
		.of_match_table = sl1_connsys_match,
		.dev_groups = sl1_connsys_groups,
	},
};
builtin_platform_driver(sl1_connsys_driver);
#endif

static int sl1_wifi_report_spm(struct seq_file *seq, void *unused)
{
	void __iomem *spm = ioremap(0x10006000, 0x1000);
	u32 first, second;

	if (!spm)
		return -ENOMEM;

	first = readl(spm + SPM_PWR_STATUS);
	second = readl(spm + SPM_PWR_STATUS_2ND);
	seq_printf(seq, "CONN SPM ctl=%#x primary=%u secondary=%u\n",
		   readl(spm + SPM_CONN_PWR_CON),
		   !!(first & SPM_CONN_STATUS), !!(second & SPM_CONN_STATUS));
	iounmap(spm);
	return 0;
}

static int sl1_wifi_read_pmic(struct seq_file *seq, struct device_node *node)
{
	void __iomem *wrap;
	u32 state, cid;
	int ret;

	wrap = of_iomap(node, 0);
	if (!wrap)
		return -ENOMEM;

	state = readl(wrap + PWRAP_WACS2_RDATA);
	if (!(state & WACS_INIT_DONE) || !(readl(wrap + PWRAP_WACS2_EN) & 1)) {
		seq_printf(seq, "PWRAP WACS2 not initialized (status=%#x)\n", state);
		goto out;
	}

	ret = readl_poll_timeout(wrap + PWRAP_WACS2_RDATA, state,
				 FIELD_GET(WACS_FSM, state) == WACS_IDLE,
				 10, 10000);
	if (ret) {
		seq_printf(seq, "PWRAP WACS2 not idle (status=%#x)\n", state);
		goto out;
	}

	/* WACS2 bit 31 remains clear, selecting a PMIC read transaction. */
	writel((MT6392_CID >> 1) << 16, wrap + PWRAP_WACS2_CMD);
	ret = readl_poll_timeout(wrap + PWRAP_WACS2_RDATA, state,
				 FIELD_GET(WACS_FSM, state) == WACS_WAIT_FOR_VALID_CLR,
				 10, 10000);
	if (ret) {
		seq_printf(seq, "PMIC read timed out (status=%#x)\n", state);
		goto out;
	}

	cid = FIELD_GET(WACS_READ_DATA, state);
	writel(1, wrap + PWRAP_WACS2_VLDCLR);
	seq_printf(seq, "PMIC register %#x = %#06x\n", MT6392_CID, cid);
out:
	iounmap(wrap);
	return 0;
}

static int sl1_wifi_report_pmic(struct seq_file *seq, void *unused)
{
	struct device_node *node;
	struct clk_bulk_data clocks[] = { { .id = "spi" }, { .id = "wrap" } };
	int ret;

	node = of_find_compatible_node(NULL, NULL, "mediatek,mt8516-pwrap");
	if (!node)
		return -ENODEV;

	/* This RAM image owns WACS2 only with the regular driver disabled. */
	if (IS_ENABLED(CONFIG_MTK_PMIC_WRAP) && of_device_is_available(node)) {
		ret = -EBUSY;
		goto put_node;
	}

	clocks[0].clk = of_clk_get_by_name(node, "spi");
	if (IS_ERR(clocks[0].clk)) {
		ret = PTR_ERR(clocks[0].clk);
		goto put_node;
	}
	clocks[1].clk = of_clk_get_by_name(node, "wrap");
	if (IS_ERR(clocks[1].clk)) {
		ret = PTR_ERR(clocks[1].clk);
		goto put_spi;
	}

	ret = clk_bulk_prepare_enable(ARRAY_SIZE(clocks), clocks);
	if (!ret) {
		mutex_lock(&sl1_pmic_lock);
		ret = sl1_wifi_read_pmic(seq, node);
		mutex_unlock(&sl1_pmic_lock);
		clk_bulk_disable_unprepare(ARRAY_SIZE(clocks), clocks);
	}
	clk_put(clocks[1].clk);

put_spi:
	clk_put(clocks[0].clk);
put_node:
	of_node_put(node);
	return ret;
}

static int __init sl1_wifi_probe(void)
{
	struct proc_dir_entry *status;

	if (!of_machine_is_compatible("cmcc,sl1"))
		return 0;

	status = proc_create_single("sl1-conn-status", 0400, NULL, sl1_wifi_report_spm);
	if (!status)
		return -ENOMEM;
	if (!proc_create_single("sl1-pmic-id", 0400, NULL, sl1_wifi_report_pmic)) {
		proc_remove(status);
		return -ENOMEM;
	}

	return 0;
}
late_initcall(sl1_wifi_probe);
