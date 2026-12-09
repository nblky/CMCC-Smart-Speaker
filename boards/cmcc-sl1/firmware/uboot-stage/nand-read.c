// SPDX-License-Identifier: GPL-2.0-or-later
#include <asm/io.h>
#include <asm/unaligned.h>
#include <linux/bch.h>
#include <linux/bitrev.h>
#include <linux/errno.h>
#include <linux/iopoll.h>
#include <linux/string.h>

#include "nand-read.h"
#ifdef CMCC_SL1_AB
#include <linux/delay.h>
#endif

#define NFI 0x11001000UL
#define TOPCKGEN 0x10000000UL
#define GPIO 0x10005000UL

#define NFI_CNFG 0x00
#define NFI_PAGEFMT 0x04
#define NFI_CON 0x08
#define NFI_ACCCON 0x0c
#define NFI_INTR_EN 0x10
#define NFI_INTR_STA 0x14
#define NFI_CMD 0x20
#define NFI_ADDRNOB 0x30
#define NFI_COLADDR 0x34
#define NFI_ROWADDR 0x38
#define NFI_STRDATA 0x40
#define NFI_CNRNB 0x44
#define NFI_DATAR 0x54
#define NFI_PIO_DIRDY 0x58
#define NFI_STA 0x60
#define NFI_CSEL 0x90
#define NFI_MASTER_STA 0x224
#define NFI_RANDOM_CFG 0x238

#define CNFG_CUSTOM (6 << 12)
#define CNFG_READ (CNFG_CUSTOM | BIT(1))
#define CNFG_BYTE_RW BIT(6)
#define CON_RESET (BIT(1) | BIT(0))
#define CON_READ ((16 << 12) | BIT(8))
#define NAND_READ_0 0x00
#define NAND_READ_START 0x30
#define NAND_READ_ID 0x90
#define NAND_RESET 0xff

#define PAGE_BYTES CMCC_NAND_PAGE_SIZE
#define SECTOR_BYTES 1024
#define RAW_SECTOR_BYTES 1056
#define RAW_PAGE_BYTES (2 * RAW_SECTOR_BYTES)
#define PAGES_PER_BLOCK 64
#define BCH_BYTES 21
#define FDM_BYTES 8
#define NAND_SIZE 0x08000000
#define NFI_TIMEOUT_US 2000

static const u16 nfi_pins[] = {
	0x7204, 0x7504, 0x7805, 0x7104, 0x7004, 0x7604, 0x6f04, 0x6e04, 0x7704,
	0x0e06, 0x1106, 0x1606, 0x1706, 0x7304, 0x7404, 0x0f06, 0x1006, 0x1501,
};

static const u8 sector_masks[PAGES_PER_BLOCK][RAW_SECTOR_BYTES] = {
#include "nand-masks.inc"
};

static int nfi_wait(u32 reg, u32 mask, u32 want)
{
	u32 value;

	/* Most FIFO bytes are ready on the first read. Only start a timer
	 * when the controller actually needs polling.
	 */
	if ((readl(NFI + reg) & mask) == want)
		return 0;

	return readl_poll_timeout(NFI + reg, value,
				  (value & mask) == want, NFI_TIMEOUT_US);
}

static int nfi_begin(void)
{
	writel(CON_RESET, NFI + NFI_CON);
	if (nfi_wait(NFI_MASTER_STA, 0xfff, 0))
		return -ETIMEDOUT;
	writel(CON_RESET, NFI + NFI_CON);
	writew(0, NFI + NFI_STRDATA);
	writew(CNFG_CUSTOM, NFI + NFI_CNFG);
	writel(0, NFI + NFI_CSEL);
	return 0;
}

static int nfi_command(u8 command)
{
	writel(command, NFI + NFI_CMD);
	return nfi_wait(NFI_STA, BIT(0), 0);
}

static int nfi_address(u8 address)
{
	writel(address, NFI + NFI_COLADDR);
	writel(0, NFI + NFI_ROWADDR);
	writew(1, NFI + NFI_ADDRNOB);
	return nfi_wait(NFI_STA, BIT(1), 0);
}

static int nfi_read(u8 *data, size_t size)
{
	/* Raw pages are a multiple of four bytes. Read ID uses byte mode. */
	bool read_words = size % sizeof(u32) == 0;

	writew(CNFG_READ | (read_words ? 0 : CNFG_BYTE_RW), NFI + NFI_CNFG);
	writel(CON_READ, NFI + NFI_CON);
	writew(1, NFI + NFI_STRDATA);
	if (read_words) {
		for (size_t i = 0; i < size; i += sizeof(u32)) {
			if (nfi_wait(NFI_PIO_DIRDY, BIT(0), BIT(0)))
				return -ETIMEDOUT;
			put_unaligned_le32(readl(NFI + NFI_DATAR), data + i);
		}
		return 0;
	}

	for (size_t i = 0; i < size; i++) {
		if (nfi_wait(NFI_PIO_DIRDY, BIT(0), BIT(0)))
			return -ETIMEDOUT;
		data[i] = readb(NFI + NFI_DATAR);
	}
	return 0;
}

static int nand_init(void)
{
	static const u8 expected_id[] = { 0xc8, 0xd1, 0x80, 0x95, 0x40 };
	u8 id[sizeof(expected_id)];

	/* Enable the original asynchronous NFI clocks and pinmux. */
	if (!(readl(TOPCKGEN + 0x004) & 0x7f))
		clrsetbits_le32(TOPCKGEN + 0x004, 0x7f, 8);
	writel(BIT(6) | BIT(7) | BIT(19), TOPCKGEN + 0x084);
	writel(BIT(2), TOPCKGEN + 0x09c);
	writel(BIT(18), TOPCKGEN + 0x0b0);
	for (size_t i = 0; i < ARRAY_SIZE(nfi_pins); i++) {
		unsigned int pin = nfi_pins[i] >> 8;
		unsigned int shift = (pin % 5) * 3;

		clrsetbits_le32(GPIO + 0x300 + (pin / 5) * 0x10,
				7 << shift, (nfi_pins[i] & 7) << shift);
	}
	writel(0x33222222, NFI + NFI_ACCCON);
	writew(0xf1, NFI + NFI_CNRNB);
	writel(3, NFI + NFI_PAGEFMT);
	writel(0, NFI + NFI_RANDOM_CFG);
	readl(NFI + NFI_INTR_STA);
	writel(0, NFI + NFI_INTR_EN);

	if (nfi_begin() || nfi_command(NAND_RESET) ||
	    nfi_wait(NFI_STA, BIT(8), 0) || nfi_begin() ||
	    nfi_command(NAND_READ_ID) || nfi_address(0) ||
	    nfi_read(id, sizeof(id)))
		return -ETIMEDOUT;

	return memcmp(id, expected_id, sizeof(id)) ? -ENODEV : 0;
}

static int nand_read_raw(unsigned int page, u8 *data)
{
	if (nfi_begin() || nfi_command(NAND_READ_0) ||
	    nfi_address(0) || nfi_address(0) ||
	    nfi_address(page & 0xff) || nfi_address((page >> 8) & 0xff) ||
	    nfi_address(0) || nfi_command(NAND_READ_START) ||
	    nfi_wait(NFI_STA, BIT(8), 0))
		return -ETIMEDOUT;

	return nfi_read(data, RAW_PAGE_BYTES);
}

static int decode_sector(struct bch_control *bch, u8 *sector, const u8 *mask)
{
	unsigned int errors[12];
	int count;

	/* The on-flash BCH codeword stores bits least significant first. */
	for (size_t i = 0; i < SECTOR_BYTES + FDM_BYTES + BCH_BYTES; i++)
		sector[i] = bitrev8(sector[i] ^ mask[i]);

	count = decode_bch(bch, sector, SECTOR_BYTES + FDM_BYTES,
			   sector + SECTOR_BYTES + FDM_BYTES, NULL, NULL, errors);
	if (count < 0)
		return count;

	for (int i = 0; i < count; i++)
		if (errors[i] / 8 < SECTOR_BYTES + FDM_BYTES)
			sector[errors[i] / 8] ^= BIT(errors[i] % 8);

	for (size_t i = 0; i < SECTOR_BYTES + FDM_BYTES; i++)
		sector[i] = bitrev8(sector[i]);

	return 0;
}

int cmcc_nand_read(u32 offset, void *buffer, size_t length, u32 *failed_page)
{
	struct bch_control *bch;
	u8 raw[RAW_PAGE_BYTES];
	u8 *out = buffer;
	int ret;

	if (!length || offset % PAGE_BYTES || length % PAGE_BYTES ||
	    offset >= NAND_SIZE || length > NAND_SIZE - offset)
		return -EINVAL;
	*failed_page = offset / PAGE_BYTES;
	ret = nand_init();
	if (ret)
		return ret;
	bch = init_bch(14, 12, 0x4443);
	if (!bch)
		return -ENOMEM;

	for (size_t done = 0; done < length; done += PAGE_BYTES) {
		unsigned int page = (offset + done) / PAGE_BYTES;
		unsigned int local = page % PAGES_PER_BLOCK;
		const u8 *mask = sector_masks[local];

		*failed_page = page;
		ret = nand_read_raw(page, raw);
		if (ret)
			break;
		if (!memchr_inv(raw, 0xff, sizeof(raw))) {
			memset(out + done, 0xff, PAGE_BYTES);
			continue;
		}

		ret = decode_sector(bch, raw, mask);
		if (!ret)
			ret = decode_sector(bch, raw + RAW_SECTOR_BYTES, mask);
		if (ret)
			break;
		if (local < 2 && raw[SECTOR_BYTES] != 0xff) {
			ret = -EBADMSG;
			break;
		}
		memcpy(out + done, raw, SECTOR_BYTES);
		memcpy(out + done + SECTOR_BYTES, raw + RAW_SECTOR_BYTES, SECTOR_BYTES);
	}

	free_bch(bch);
	return ret;
}

#ifdef CMCC_SL1_AB
/* Erase only the one-shot record in MISC's last eraseblock. */
int cmcc_erase_trial_record(void)
{
	const u32 page = 0xea0000 / PAGE_BYTES;
	u32 value;
	u8 status;
	if (nfi_begin() || nfi_command(0x60) ||
	    nfi_address(page & 0xff) || nfi_address((page >> 8) & 0xff) ||
	    nfi_address(page >> 16) || nfi_command(0xd0))
		return -EIO;
	udelay(10);
	if (readl_poll_timeout(NFI + NFI_STA, value, !(value & BIT(8)), 20000) ||
	    nfi_begin() ||
	    nfi_command(0x70) || nfi_read(&status, 1))
		return -EIO;
	return (status & 0x41) == 0x40 ? 0 : -EIO;
}
#endif
