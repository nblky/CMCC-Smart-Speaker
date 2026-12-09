// SPDX-License-Identifier: GPL-2.0-or-later
/* Exercise the production selector and FDT handoff with NAND and MMIO in RAM. */
#include <assert.h>
#include <errno.h>
#include <libfdt.h>
#include <setjmp.h>
#include <stdbool.h>
#include <stdint.h>
#include <stdio.h>
#include <string.h>
#include <zlib.h>

typedef uint8_t u8;
typedef uint32_t u32;
typedef unsigned long ulong;
#define __iomem
#define __aligned(n) __attribute__((aligned(n)))
#define U_BOOT_CMD(...)
#define CMD_RET_FAILURE 1
#define CMCC_NAND_PAGE_SIZE 2048
#define CMCC_BOOTIMG1 0x240000
#define CMCC_BOOTIMG2 0x800000
#define CONFIG_FASTBOOT_BUF_ADDR 0x40800000
struct bd_info;
struct cmd_tbl;
static u8 pages[3][2048];
static _Alignas(8) u8 original[32768], fdt[32768];
static bool erase_fails, reject_fit, watchdog;
static unsigned int handoff, loaded;
static jmp_buf reset;
static void writel(u32 v, void *reg)
{
	if ((uintptr_t)reg == 0x10007000)
		watchdog = v & 1;
}
static void *memchr_inv(const void *p, int byte, size_t n)
{
	for (size_t i = 0; i < n; i++)
		if (((const u8 *)p)[i] != byte)
			return (u8 *)p + i;
	return NULL;
}
static int load_nand_image(u32 offset, void *data, u32 size)
{
	assert(offset >= 0xe60000 && offset <= 0xea0000 && size == 2048);
	memcpy(data, pages[(offset - 0xe60000) / 0x20000], size);
	return 0;
}
static int cmcc_erase_trial_record(void)
{
	if (erase_fails)
		return -1;
	memset(pages[2], 0xff, 2048);
	return 0;
}
static const char *load_boot_fit(void *addr, u32 offset)
{
	loaded = offset == CMCC_BOOTIMG1 ? 1 : 2;
	return reject_fit && loaded == 1 ? "invalid FIT" : NULL;
}
static int run_commandf(const char *format, ulong addr);
#include "../firmware/uboot-stage/ab-boot.inc"

static int run_commandf(const char *format, ulong addr)
{
	const char *args;
	int chosen;
	assert(fdt_open_into(original, fdt, sizeof(fdt)) == 0);
	assert(ft_board_setup(fdt, NULL) == 0);
	chosen = fdt_path_offset(fdt, "/chosen");
	args = fdt_getprop(fdt, chosen, "bootargs", NULL);
	assert(strstr(args, loaded == 1 ? "ubi.mtd=ROOTFS1," : "ubi.mtd=ROOTFS2,"));
	assert(fdt32_to_cpu(*(const fdt32_t *)fdt_getprop(fdt, chosen, "cmcc,ab-slot", NULL)) == loaded);
	assert(watchdog == !!fdt32_to_cpu(*(const fdt32_t *)fdt_getprop(fdt, chosen, "cmcc,ab-trial", NULL)));
	assert(!!fdt_getprop(fdt, fdt_path_offset(fdt, PARTS "240000"), "read-only", NULL) == (loaded == 1));
	assert(!!fdt_getprop(fdt, fdt_path_offset(fdt, PARTS "3ec0000"), "read-only", NULL) == (loaded == 2));
	handoff = loaded;
	longjmp(reset, 1);
}

static void record(int block, u32 generation, u32 slot)
{
	u32 words[] = {0x31424153, generation, slot, 0};
	words[3] = crc32(0, (const u8 *)words, 12);
	memcpy(pages[block], words, sizeof(words));
}
static void boot(unsigned int expected, bool trial)
{
	watchdog = false;
	if (!setjmp(reset)) {
		do_boot_ab(NULL, 0, 0, NULL);
		assert(false);
	}
	assert(handoff == expected && watchdog == trial);
}
int main(int argc, char **argv)
{
	assert(argc == 2);
	FILE *dt = fopen(argv[1], "rb");
	assert(dt && fread(original, 1, sizeof(original), dt) > 0);
	fclose(dt);
	memset(pages, 0xff, sizeof(pages));
	boot(2, false);
	record(2, 1, 1);
	erase_fails = true;
	boot(2, false);
	erase_fails = false;
	boot(1, true);
	boot(2, false); /* Power loss or reset before confirmation. */
	record(2, 1, 1);
	reject_fit = true;
	boot(2, false);
	reject_fit = false;
	record(1, 1, 1); /* Healthy A confirmed by Linux. */
	boot(1, false);
	record(2, 2, 2);
	boot(2, true);
	boot(1, false);
	record(0, 2, 2);
	boot(2, false);
	pages[0][12] ^= 1; /* Torn commit, prior generation survives. */
	boot(1, false);
	puts("SL1 boot selection, rollback and slot-specific DT verified");
}
