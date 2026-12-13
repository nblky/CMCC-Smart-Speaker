// SPDX-License-Identifier: GPL-2.0-only
/* Factory U-Boot runs keyman init and loads the active nkey copy into BL31.
 * Use only the two public radio records from that session. */
#include <linux/arm-smccc.h>
#include <linux/cmcc-radio.h>
#include <linux/io.h>
#include <linux/of_address.h>

#define STORAGE_IN   0x82000023
#define STORAGE_OUT  0x82000024
#define STORAGE_READ 0x82000061

static unsigned long storage_smc(u32 command)
{
	struct arm_smccc_res res;

	arm_smccc_smc(command, 0, 0, 0, 0, 0, 0, 0, &res);
	return res.a0;
}

static bool read_mac(void __iomem *in, void __iomem *out, const char *name, u8 *addr)
{
	u8 text[18];
	u32 len = strlen(name);

	writel(len, in);
	writel(sizeof(text), in + 4);
	memcpy_toio(in + 8, name, len);
	wmb();
	if (storage_smc(STORAGE_READ))
		return false;
	rmb();
	len = readl(out);
	if (len > sizeof(text))
		return false;
	memcpy_fromio(text, out + 4, len);
	return cmcc_parse_mac(text, len, addr);
}

int cmcc_factory_read(struct cmcc_radio *radio)
{
	struct device_node *node;
	struct resource region;
	unsigned long input, output;
	void __iomem *in, *out;
	bool wifi, bt, reserved;

	if (!of_machine_is_compatible("cmcc,cmcc-s1"))
		return -ENODEV;
	node = of_find_node_by_path("/reserved-memory/secmon@5000000");
	if (!node)
		return -ENODEV;
	reserved = of_property_read_bool(node, "no-map") &&
		   !of_address_to_resource(node, 0, &region);
	of_node_put(node);
	if (!reserved || region.start != 0x05000000 || resource_size(&region) < 0x41000)
		return -EINVAL;
	input = storage_smc(STORAGE_IN);
	output = storage_smc(STORAGE_OUT);
	if (input != region.start || output != region.start + 0x40000)
		return -EOPNOTSUPP;
	in = ioremap_cache(input, PAGE_SIZE);
	if (!in)
		return -ENOMEM;
	out = ioremap_cache(output, PAGE_SIZE);
	if (!out) {
		iounmap(in);
		return -ENOMEM;
	}
	wifi = read_mac(in, out, "mac_wifi", radio->wifi);
	bt = read_mac(in, out, "mac_bt", radio->bt);
	iounmap(out);
	iounmap(in);
	pr_info("cmcc-radio: BL31 mac_wifi=%s mac_bt=%s\n",
		wifi ? "valid" : "missing", bt ? "valid" : "missing");
	return wifi || bt ? 0 : -ENODATA;
}
