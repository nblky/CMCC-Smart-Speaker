// SPDX-License-Identifier: GPL-2.0-only
/* Sample the same AXG reboot mode as U-Boot's get_rebootmode, once per boot. */
#include <linux/bitfield.h>
#include <linux/init.h>
#include <linux/io.h>
#include <linux/kobject.h>
#include <linux/of.h>
#include <linux/sysfs.h>

#define AXG_AO_SEC_SD_CFG15 0xff80023c

static const char * const modes[] = {
	"cold_boot", "normal", "factory_reset", "update",
	"fastboot", "suspend_off", "hibernate", "bootloader",
	"shutdown_reboot", "rpmbp", "quiescent", "rescueparty",
	"kernel_panic", "watchdog_reboot", "recovery_quiescent", "ffv",
};
static unsigned int mode __ro_after_init;

static ssize_t cmcc_reset_reason_show(struct kobject *kobj,
				      struct kobj_attribute *attr, char *buf)
{
	return sysfs_emit(buf, "%u %s\n", mode, modes[mode]);
}

static struct kobj_attribute reset_reason = __ATTR_RO(cmcc_reset_reason);

static int __init cmcc_s1_reset_init(void)
{
	void __iomem *reg;

	if (!of_machine_is_compatible("cmcc,cmcc-s1"))
		return 0;
	reg = ioremap(AXG_AO_SEC_SD_CFG15, sizeof(u32));
	if (!reg)
		return -ENOMEM;
	mode = FIELD_GET(GENMASK(15, 12), readl(reg));
	iounmap(reg);
	pr_info("CMCC-S1: AXG reboot mode %u %s\n", mode, modes[mode]);
	return sysfs_create_file(firmware_kobj, &reset_reason.attr);
}
device_initcall(cmcc_s1_reset_init);
