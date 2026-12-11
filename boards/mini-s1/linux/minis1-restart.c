// SPDX-License-Identifier: GPL-2.0-only
#include <linux/delay.h>
#include <linux/clk.h>
#include <linux/io.h>
#include <linux/mfd/syscon.h>
#include <linux/module.h>
#include <linux/platform_device.h>
#include <linux/reboot.h>
#include <linux/regmap.h>

#define WDT_DATA        0x00
#define WDT_ENABLE      0x04
#define WDT_COUNTER     0x08
#define WDT_CONTROL     0x0c
#define TCU_STOP_CLEAR  0x3c
#define TCU_WDT_STOP    BIT(16)
#define WDT_RTC_DIV64   0x1a

struct minis1_restart {
	void __iomem *wdt;
	struct regmap *tcu;
};

static int minis1_restart_system(struct sys_off_data *data)
{
	struct minis1_restart *restart = data->cb_data;

	regmap_write(restart->tcu, TCU_STOP_CLEAR, TCU_WDT_STOP);
	writel(0, restart->wdt + WDT_COUNTER);
	writel(2, restart->wdt + WDT_DATA);
	writel(WDT_RTC_DIV64, restart->wdt + WDT_CONTROL);
	writel(0, restart->wdt + WDT_ENABLE);
	writel(1, restart->wdt + WDT_ENABLE);
	mdelay(100);
	return NOTIFY_DONE;
}

static int minis1_restart_probe(struct platform_device *pdev)
{
	struct device *dev = &pdev->dev;
	struct minis1_restart *restart;
	struct clk *clock;

	restart = devm_kzalloc(dev, sizeof(*restart), GFP_KERNEL);
	if (!restart)
		return -ENOMEM;
	clock = devm_clk_get_enabled(dev, NULL);
	if (IS_ERR(clock))
		return dev_err_probe(dev, PTR_ERR(clock), "TCU clock\n");
	restart->wdt = devm_platform_ioremap_resource(pdev, 0);
	if (IS_ERR(restart->wdt))
		return PTR_ERR(restart->wdt);
	restart->tcu = syscon_regmap_lookup_by_phandle(dev->of_node, "ingenic,tcu");
	if (IS_ERR(restart->tcu))
		return dev_err_probe(dev, PTR_ERR(restart->tcu), "TCU register map\n");

	return devm_register_restart_handler(dev, minis1_restart_system, restart);
}

static const struct of_device_id minis1_restart_match[] = {
	{ .compatible = "baidu,minis1-restart" },
	{}
};
MODULE_DEVICE_TABLE(of, minis1_restart_match);

static struct platform_driver minis1_restart_driver = {
	.probe = minis1_restart_probe,
	.driver = {
		.name = "minis1-restart",
		.of_match_table = minis1_restart_match,
	},
};
module_platform_driver(minis1_restart_driver);
MODULE_LICENSE("GPL");
