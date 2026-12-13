// SPDX-License-Identifier: GPL-2.0
// Read the two AXG power PWM duty registers from the RAM diagnostic only.
#include <linux/init.h>
#include <linux/io.h>
#include <linux/of.h>
#include <linux/proc_fs.h>
#include <linux/seq_file.h>

static void __iomem *pwm_b;
static void __iomem *pwm_d;

static int s1_pwm_show(struct seq_file *seq, void *unused)
{
	seq_printf(seq, "%08x %08x\n", readl(pwm_b), readl(pwm_d));
	return 0;
}

static int __init s1_pwm_init(void)
{
	if (!of_machine_is_compatible("cmcc,cmcc-s1"))
		return -ENODEV;

	pwm_b = ioremap(0xff807004, sizeof(u32));
	pwm_d = ioremap(0xff802004, sizeof(u32));
	if (pwm_b && pwm_d && proc_create_single("s1_pwm", 0400, NULL, s1_pwm_show))
		return 0;
	if (pwm_b)
		iounmap(pwm_b);
	if (pwm_d)
		iounmap(pwm_d);
	return -ENOMEM;
}
late_initcall(s1_pwm_init);
