// SPDX-License-Identifier: GPL-2.0-only
/* The S1 upgrade DTB lacks the /unifykey node required by U-Boot keyman.
 * Populate BL31's RAM buffer from NAND when the session has no radio IDs. */
#include <linux/arm-smccc.h>
#include <linux/cmcc-radio.h>
#include <linux/io.h>
#include <linux/mtd/mtd.h>
#include <linux/of_address.h>
#include <linux/sizes.h>
#include <linux/slab.h>
#include <linux/unaligned.h>

#define STORAGE_IN        0x82000023
#define STORAGE_OUT       0x82000024
#define STORAGE_BLOCK     0x82000025
#define STORAGE_SIZE      0x82000027
#define STORAGE_READ      0x82000061
#define STORAGE_NOTIFY_EX 0x82000069
#define STORAGE_SET_ENCTYPE 0x8200006a

#define NKEY_START SZ_4M
#define NKEY_END   (NKEY_START + SZ_1M)
#define NKEY_SIZE  SZ_32K
/* S1's 2015.01 amlnf_key_read copies from offset zero, excluding the
 * last word. NAND slots still occupy all 16 pages. */
#define NKEY_PAYLOAD (NKEY_SIZE - sizeof(u32))

static unsigned long storage_smc(u32 command, u32 arg)
{
	struct arm_smccc_res res;

	arm_smccc_smc(command, arg, 0, 0, 0, 0, 0, 0, &res);
	return res.a0;
}

/* AXG uses all eight free OOB bytes for the tag, erase count and a
 * 15-bit generation. Reject interrupted writes and mixed generations. */
static int read_nkey(struct mtd_info *master, loff_t offset, u8 *buf)
{
	u8 tag[8];
	int generation = -1;
	u32 pos;

	for (pos = 0; pos < NKEY_SIZE; pos += master->writesize) {
		struct mtd_oob_ops ops = {
			.mode = MTD_OPS_AUTO_OOB,
			.len = master->writesize,
			.datbuf = buf + pos,
			.ooblen = sizeof(tag),
			.oobbuf = tag,
		};
		int ret = mtd_read_oob(master, offset + pos, &ops);
		int stamp;

		if (ret && !mtd_is_bitflip(ret))
			return ret;
		if (ops.retlen != ops.len || ops.oobretlen != sizeof(tag) ||
		    memcmp(tag, "nkey", 4))
			return -ENODATA;
		stamp = get_unaligned_le16(tag + 6) & 0x7fff;
		if (pos && stamp != generation)
			return -EBADMSG;
		generation = stamp;
	}
	return generation;
}

static int load_nkey(void __iomem *block)
{
	struct mtd_info *boot, *master;
	int newest = -1, ret = -ENODATA;
	loff_t offset;
	u8 *buf;

	boot = get_mtd_device_nm("boot");
	if (IS_ERR(boot))
		return -EPROBE_DEFER;
	master = mtd_get_master(boot);
	if (!mtd_type_is_nand(master) || master->size != SZ_256M ||
	    master->erasesize != SZ_128K || master->writesize != SZ_2K ||
	    master->oobavail != 8 || mtd_get_master_ofs(boot, 0) != 0x02400000 ||
	    boot->size != 0x00f00000) {
		ret = -ENODEV;
		goto out;
	}
	buf = kmalloc(NKEY_SIZE, GFP_KERNEL);
	if (!buf) {
		ret = -ENOMEM;
		goto out;
	}
	/* The stock format appends four copies per block before advancing
	 * the generation. The highest complete slot wins within a block. */
	for (offset = NKEY_START; offset < NKEY_END; offset += NKEY_SIZE) {
		int generation = read_nkey(master, offset, buf);

		if (generation < 0 || generation < newest)
			continue;
		memcpy_toio(block, buf, NKEY_PAYLOAD);
		newest = generation;
		ret = 0;
	}
	kfree_sensitive(buf);
out:
	put_mtd_device(boot);
	return ret;
}

static int init_storage(phys_addr_t base)
{
	unsigned long addr = storage_smc(STORAGE_BLOCK, 0);
	unsigned long size = storage_smc(STORAGE_SIZE, 0);
	unsigned long status;
	void __iomem *block;
	int ret;

	/* U-Boot keyman already notified BL31 on boards with the stock DTB.
	 * On the upgrade DTB, avoid querying an empty store before notify. */
	if (size == NKEY_PAYLOAD)
		return 0;
	if (addr != base + 0x80000 || size < NKEY_SIZE || size > SZ_256K)
		return -EOPNOTSUPP;
	block = ioremap_cache(addr, size);
	if (!block)
		return -ENOMEM;
	/* The factory S1 DTB uses the default BL31 storage format. */
	status = storage_smc(STORAGE_SET_ENCTYPE, 0);
	if (status)
		pr_warn("cmcc-radio: BL31 storage format status=%ld\n", (long)status);
	ret = load_nkey(block);
	if (!ret) {
		memset_io(block + NKEY_PAYLOAD, 0, size - NKEY_PAYLOAD);
		wmb();
		storage_smc(STORAGE_NOTIFY_EX, NKEY_PAYLOAD);
		size = storage_smc(STORAGE_SIZE, 0);
		pr_info("cmcc-radio: loaded NAND nkey, BL31 size=%lu\n", size);
		if (size != NKEY_PAYLOAD)
			ret = -EBADMSG;
	}
	iounmap(block);
	return ret;
}

static bool read_mac(void __iomem *in, void __iomem *out, const char *name, u8 *addr)
{
	u8 text[17];
	u32 len = strlen(name);
	unsigned long status;

	writel(len, in);
	writel(sizeof(text), in + 4);
	memcpy_toio(in + 8, name, len);
	wmb();
	status = storage_smc(STORAGE_READ, 0);
	if (status) {
		pr_warn("cmcc-radio: BL31 %s read status=%ld\n", name, (long)status);
		return false;
	}
	rmb();
	len = readl(out);
	if (len <= sizeof(text)) {
		memcpy_fromio(text, out + 4, len);
		if (cmcc_parse_mac(text, len, addr))
			return true;
	}
	pr_warn("cmcc-radio: BL31 %s invalid MAC, length=%u\n", name, len);
	return false;
}

int cmcc_factory_read(struct cmcc_radio *radio)
{
	struct device_node *node;
	struct resource region;
	unsigned long input, output;
	void __iomem *in, *out;
	bool wifi, bt, reserved;
	int ret;

	if (!of_machine_is_compatible("cmcc,cmcc-s1"))
		return -ENODEV;
	node = of_find_node_by_path("/reserved-memory/secmon@5000000");
	if (!node)
		return -ENODEV;
	reserved = of_property_read_bool(node, "no-map") &&
		   !of_address_to_resource(node, 0, &region);
	of_node_put(node);
	if (!reserved || region.start != 0x05000000 || resource_size(&region) < 0xc0000)
		return -EINVAL;
	input = storage_smc(STORAGE_IN, 0);
	output = storage_smc(STORAGE_OUT, 0);
	if (input != region.start || output != region.start + 0x40000)
		return -EOPNOTSUPP;
	ret = init_storage(region.start);
	if (ret)
		return ret;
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
