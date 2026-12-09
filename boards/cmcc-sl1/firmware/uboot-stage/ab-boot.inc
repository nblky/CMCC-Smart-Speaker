// SPDX-License-Identifier: GPL-2.0-or-later
/* Included only in the A/B cold-boot image. The factory MISC block is reserved. */
#define CTRL_BASE 0xe60000U
#define ERASE_SIZE 0x20000U
#define PARTS "/soc/nand-controller@11001000/nand@0/partitions/partition@"
static unsigned int boot_slot;
static bool trial_boot;
static struct {
	u32 magic, generation, slot, checksum;
} state;
static u8 ctrl_page[CMCC_NAND_PAGE_SIZE] __aligned(4);

static int read_record(unsigned int index)
{
	if (load_nand_image(CTRL_BASE + index * ERASE_SIZE, ctrl_page, sizeof(ctrl_page)))
		return -EIO;
	memcpy(&state, ctrl_page, sizeof(state));
	if (state.magic != 0x31424153 || state.slot < 1 || state.slot > 2 ||
	    !state.generation || state.checksum != crc32(0, ctrl_page, 12))
		return -EINVAL;
	return 0;
}

static void trial_watchdog(bool enable)
{
	void __iomem *base = (void __iomem *)0x10007000UL;
	if (enable) {
		writel((30 << 11) | 8, base + 4);
		writel(0x1971, base + 8);
	}
	writel(0x22000000 | (enable ? 5 : 0), base);
}

int ft_board_setup(void *blob, struct bd_info *bd)
{
	static const char * const open_paths[][3] = {
		{ PARTS "800000", PARTS "3ec0000", PARTS "e60000" },
		{ PARTS "240000", PARTS "11c0000", PARTS "e60000" },
	};
	int chosen, len;
	const char *args;
	char line[512], *root;

	if (!boot_slot)
		return 0;
	/* A legacy slot-B FIT still boots during the one-time migration. */
	if (fdt_path_offset(blob, PARTS "e60000") < 0)
		return boot_slot == 2 && !trial_boot ? 0 : -EINVAL;
	chosen = fdt_path_offset(blob, "/chosen");
	args = fdt_getprop(blob, chosen, "bootargs", &len);
	if (!args || len <= 0 || len > sizeof(line) || args[len - 1])
		return -EINVAL;
	memcpy(line, args, len);
	root = strstr(line, "ubi.mtd=ROOTFS2,2048");
	if (!root)
		return -EINVAL;
	root[strlen("ubi.mtd=ROOTFS")] = '0' + boot_slot;
	if (fdt_setprop_string(blob, chosen, "bootargs", line) ||
	    fdt_setprop_u32(blob, chosen, "cmcc,ab-slot", boot_slot) ||
	    fdt_setprop_u32(blob, chosen, "cmcc,ab-trial", trial_boot))
		return -EINVAL;
	for (unsigned int i = 0; i < 3; i++) {
		int node = fdt_path_offset(blob, open_paths[boot_slot - 1][i]);
		if (node < 0 || fdt_delprop(blob, node, "read-only"))
			return -EINVAL;
	}
	return 0;
}

static int start_slot(unsigned int slot, bool trial)
{
	const char *error;
	boot_slot = slot;
	trial_boot = trial;
	error = load_boot_fit((void *)CONFIG_FASTBOOT_BUF_ADDR,
			      slot == 1 ? CMCC_BOOTIMG1 : CMCC_BOOTIMG2);
	if (!error) {
		if (trial)
			trial_watchdog(true);
		run_commandf("bootm 0x%lx", (ulong)CONFIG_FASTBOOT_BUF_ADDR);
		if (trial)
			trial_watchdog(false);
	}
	boot_slot = 0;
	trial_boot = false;
	return CMD_RET_FAILURE;
}

static int do_boot_ab(struct cmd_tbl *cmdtp, int flag, int argc, char *const argv[])
{
	u32 generation = 0, confirmed = 2;
	for (unsigned int i = 0; i < 2; i++) {
		if (!read_record(i) && state.generation > generation &&
		    (state.generation & 1) == i) {
			generation = state.generation;
			confirmed = state.slot;
		}
	}
	if (!read_record(2) && state.generation == generation + 1 &&
	    state.slot != confirmed && !cmcc_erase_trial_record() &&
	    !load_nand_image(CTRL_BASE + 2 * ERASE_SIZE, ctrl_page, sizeof(ctrl_page)) &&
	    !memchr_inv(ctrl_page, 0xff, sizeof(ctrl_page)))
		start_slot(3 - confirmed, true);
	return start_slot(confirmed, false);
}
U_BOOT_CMD(boot_ab, 1, 0, do_boot_ab, "boot the SL1 confirmed or one-shot trial slot", "");
