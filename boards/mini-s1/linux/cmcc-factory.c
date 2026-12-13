// SPDX-License-Identifier: GPL-2.0-only
/* The stock macgen uses the same jz-spinand-fmw record for both radios. */
#include <linux/cmcc-radio.h>
#include <linux/crc32.h>
#include <linux/mtd/mtd.h>
#include <linux/of.h>
#include <linux/sizes.h>
#include <linux/unaligned.h>

static bool read_record(struct mtd_info *master, loff_t offset, u8 *addr)
{
	u8 record[8 + 17];
	size_t copied;
	u32 len, checksum;
	int ret;

	if (mtd_block_isbad(master, offset))
		return false;
	ret = mtd_read(master, offset, sizeof(record), &copied, record);
	if ((ret && !mtd_is_bitflip(ret)) || copied != sizeof(record))
		return false;
	len = get_unaligned_le32(record);
	checksum = get_unaligned_le32(record + 4);
	if ((len != 12 && len != 17) || crc32_le(~0U, record + 8, len) != checksum)
		return false;
	return cmcc_parse_mac(record + 8, len, addr);
}

int cmcc_factory_read(struct cmcc_radio *radio)
{
	struct mtd_info *boot, *master;
	loff_t offset;
	int ret = -ENODATA;

	if (!of_machine_is_compatible("baidu,minis1-box-v2"))
		return -ENODEV;
	boot = get_mtd_device_nm("uboot");
	if (IS_ERR(boot))
		return -EPROBE_DEFER;
	master = mtd_get_master(boot);
	if (!mtd_type_is_nand(master) || master->size != SZ_128M ||
	    master->erasesize != SZ_128K || master->writesize != SZ_2K ||
	    boot->size != SZ_1M || mtd_get_master_ofs(boot, 0)) {
		ret = -ENODEV;
		goto out;
	}
	/* The vendor MTD size excludes two MiB. MAC copies occupy the first
	 * reserved MiB, one per eraseblock. The last MiB belongs to the SN. */
	for (offset = master->size - SZ_2M; offset < master->size - SZ_1M;
	     offset += master->erasesize) {
		if (read_record(master, offset, radio->wifi)) {
			memcpy(radio->bt, radio->wifi, ETH_ALEN);
			pr_info("cmcc-radio: WLAN and Bluetooth from factory FMW (CRC valid)\n");
			ret = 0;
			break;
		}
	}
out:
	put_mtd_device(boot);
	return ret;
}
