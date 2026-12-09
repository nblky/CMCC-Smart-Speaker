// SPDX-License-Identifier: GPL-2.0-or-later
#include <command.h>
#include <console.h>
#include <env.h>
#include <fastboot.h>
#include <fdt_support.h>
#include <image.h>
#include <linux/libfdt.h>
#include <linux/kernel.h>
#include <linux/string.h>
#include <u-boot/crc.h>
#include <time.h>
#include <vsprintf.h>

#ifdef CMCC_SL1_NAND
#include <u-boot/sha256.h>
#include "nand-read.h"

#define CMCC_BOOTIMG1 0x0240000U
#define CMCC_BOOTIMG2 0x0800000U
#define CMCC_BOOTIMG_SIZE 0x05c0000U
#define CMCC_NAND_CHECK_ADDR 0x42000000UL
#endif

void fastboot_oem_board(char *parameter, void *data, u32 size, char *response);

static u32 fit_word_crc32(const void *data, u32 size)
{
	const volatile u32 *words = data;
	u32 count = size / sizeof(*words);
	u32 crc = ~0U;

	for (u32 i = 0; i < count; i++)
		crc = __builtin_aarch64_crc32w(crc, words[i]);
	return crc32(~crc, (const u8 *)data + count * sizeof(*words),
		     size % sizeof(*words));
}

static void read_boot_log(char *response)
{
	char line[FASTBOOT_RESPONSE_LEN - 6];

	if (console_record_isempty()) {
		fastboot_okay(NULL, response);
		return;
	}
	if (console_record_readline(line, sizeof(line)) < 0) {
		fastboot_fail("Cannot read boot log", response);
		return;
	}
	fastboot_response("OKAY", response, " %s", line);
}

#ifdef CMCC_SL1_NAND
static int load_nand_image(u32 offset, void *data, u32 size)
{
	u32 failed_page;
	int ret;

	ret = cmcc_nand_read(offset, data, size, &failed_page);
	if (ret)
		printf("NAND read failed at page %#x, error %d\n", failed_page, ret);
	return ret;
}

static void check_stock_bootimg(char *response)
{
	void *data = (void *)CMCC_NAND_CHECK_ADDR;
	u8 hash[SHA256_SUM_LEN];

	console_record_reset_enable();
	if (load_nand_image(CMCC_BOOTIMG1, data, CMCC_BOOTIMG_SIZE)) {
		fastboot_fail("NAND read failed", response);
		return;
	}
	sha256_csum_wd(data, CMCC_BOOTIMG_SIZE, hash, CHUNKSZ_SHA256);
	for (size_t start = 0; start < SHA256_SUM_LEN; start += 16) {
		printf("BOOTIMG1 SHA256[%lu] ", (ulong)start);
		for (size_t i = start; i < start + 16; i++)
			printf("%02x", hash[i]);
		puts("\n");
	}
	fastboot_okay("NAND_READ_OK", response);
}

static bool fit_has_embedded_data(const void *fit)
{
	int images = fdt_path_offset(fit, "/images");
	int image, length;

	if (images < 0)
		return false;
	fdt_for_each_subnode(image, fit, images) {
		if (fdt_getprop(fit, image, "data-offset", NULL) ||
		    fdt_getprop(fit, image, "data-position", NULL) ||
		    !fdt_getprop(fit, image, "data", &length) || length <= 0)
			return false;
	}
	return true;
}

static const char *load_boot_fit(void *fit, u32 offset)
{
	u32 size, rounded;

	if (load_nand_image(offset, fit, CMCC_NAND_PAGE_SIZE))
		return "NAND read failed";
	size = fdt_totalsize(fit);
	if (fdt_check_header(fit) || size < sizeof(struct fdt_header) ||
	    size > CMCC_BOOTIMG_SIZE)
		return "Invalid BOOTIMG2 FIT header";
	rounded = ALIGN(size, CMCC_NAND_PAGE_SIZE);
	if (rounded > CMCC_NAND_PAGE_SIZE &&
	    load_nand_image(offset + CMCC_NAND_PAGE_SIZE,
			    (u8 *)fit + CMCC_NAND_PAGE_SIZE,
			    rounded - CMCC_NAND_PAGE_SIZE))
		return "NAND read failed";
	if (fdt_check_full(fit, size) || !fit_has_embedded_data(fit))
		return "Invalid BOOTIMG2 FIT";
	return NULL;
}

#ifdef CMCC_SL1_AB
#include <asm/io.h>
#include "ab-boot.inc"
#elif defined(CMCC_SL1_AUTOBOOT)
static ulong bootm_start;
static u32 slot_load_ms;
static bool booting_slot2;

int ft_board_setup(void *blob, struct bd_info *bd)
{
	if (booting_slot2) {
		int chosen = fdt_path_offset(blob, "/chosen");
		fdt32_t timings[] = {
			cpu_to_fdt32(slot_load_ms),
			cpu_to_fdt32(get_timer(bootm_start)),
		};

		if (chosen >= 0)
			fdt_setprop(blob, chosen, "cmcc,slot2-timings-ms",
				    timings, sizeof(timings));
	}
	return 0;
}

static int do_boot_slot2(struct cmd_tbl *cmdtp, int flag, int argc, char *const argv[])
{
	ulong start = get_timer(0);
	const char *error = load_boot_fit((void *)CONFIG_FASTBOOT_BUF_ADDR, CMCC_BOOTIMG2);
	int ret;

	if (error) {
		printf("BOOTIMG2: %s\n", error);
		return CMD_RET_FAILURE;
	}
	slot_load_ms = get_timer(start);
	bootm_start = get_timer(0);
	booting_slot2 = true;
	ret = run_commandf("bootm 0x%lx", (ulong)CONFIG_FASTBOOT_BUF_ADDR);
	booting_slot2 = false;
	return ret;
}

U_BOOT_CMD(boot_slot2, 1, 0, do_boot_slot2, "boot the NAND BOOTIMG2 FIT", "");
#endif
#endif

void fastboot_oem_board(char *parameter, void *data, u32 size, char *response)
{
	static const char staged_prefix[] = "prepare-staged-linux=";
	char start[32];
	static const struct {
		const char *command;
		const char *failure;
		bool needs_ramdisk;
	} phases[] = {
		{NULL, "FIT or DTB load failed", false},
		{"bootm loados", "Kernel load failed", false},
		{"bootm ramdisk", "Initramfs relocation failed", true},
		{"bootm fdt", "DTB relocation failed", false},
		{"bootm prep", "Linux setup failed", false},
	};

	if (parameter && !strcmp(parameter, "boot-log")) {
		read_boot_log(response);
		return;
	}
#ifdef CMCC_SL1_NAND
	if (parameter && !strcmp(parameter, "check-bootimg1")) {
		check_stock_bootimg(response);
		return;
	}
	if (parameter && !strcmp(parameter, "prepare-bootimg2")) {
		const char *error;

		console_record_reset_enable();
		data = (void *)CONFIG_FASTBOOT_BUF_ADDR;
		error = load_boot_fit(data, CMCC_BOOTIMG2);
		if (error) {
			fastboot_fail(error, response);
			return;
		}
		size = fdt_totalsize(data);
	} else
#endif
	if (parameter && !strncmp(parameter, staged_prefix, sizeof(staged_prefix) - 1)) {
		const char *length = parameter + sizeof(staged_prefix) - 1;
		char *end;
		ulong staged_size = hextoul(length, &end);

		if (strlen(length) != 8 || *end || staged_size > CONFIG_FASTBOOT_BUF_SIZE) {
			fastboot_fail("Invalid staged FIT size", response);
			return;
		}
		data = (void *)CONFIG_FASTBOOT_BUF_ADDR;
		size = staged_size;
	} else if (!parameter || strcmp(parameter, "prepare-linux")) {
		fastboot_fail("Expected a Linux preparation or boot-log command", response);
		return;
	}

	console_record_reset_enable();
	printf("FIT download: %u bytes, CRC32 %08x\n", size, crc32(0, data, size));
	if (!((ulong)data & 3))
		printf("FIT CRC32 with word reads: %08x\n", fit_word_crc32(data, size));
	if (size < sizeof(struct fdt_header) || fdt_check_header(data) ||
	    fdt_totalsize(data) > size) {
		fastboot_fail("Invalid FIT", response);
		return;
	}

	snprintf(start, sizeof(start), "bootm start 0x%lx", (ulong)data);
	for (size_t i = 0; i < ARRAY_SIZE(phases); i++) {
		const char *command = phases[i].command ?: start;

		if (phases[i].needs_ramdisk && images.rd_start == images.rd_end)
			continue;

		printf("%s\n", command);
		if (run_command(command, 0)) {
			fastboot_fail(phases[i].failure, response);
			return;
		}
	}
	printf("Linux entry 0x%lx, %lu bytes\n", images.ep, images.os.image_len);
	printf("Loaded kernel CRC32: %08x\n",
	       crc32(0, (const void *)images.ep, images.os.image_len));
	/* Run bootm after Fastboot unregisters the USB gadget. */
	if (env_set("fastboot_bootcmd", "setenv cmcc_linux_go yes")) {
		fastboot_fail("Cannot record boot command", response);
		return;
	}
	fastboot_okay("LINUX_PREPARED", response);
}
