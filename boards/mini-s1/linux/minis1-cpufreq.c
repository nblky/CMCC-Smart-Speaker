// SPDX-License-Identifier: GPL-2.0-only
/* Fixed-rail X1830 CPU operating points for the CMCC-MINI S1I factory SPL. */
#include <linux/clk.h>
#include <linux/cpu.h>
#include <linux/init.h>
#include <linux/of.h>
#include <linux/platform_device.h>
#include <linux/pm_opp.h>

static int __init minis1_cpufreq_init(void)
{
	struct platform_device *pdev;
	struct device *dev;
	struct clk *cpu, *l2;
	unsigned long ceiling, cache_rate, ratio, rate;
	int ret = 0;

	if (!of_machine_is_compatible("baidu,minis1-box-v2"))
		return 0;
	dev = get_cpu_device(0);
	if (!dev)
		return -ENODEV;
	cpu = of_clk_get_by_name(dev->of_node, "cpu");
	if (IS_ERR(cpu))
		return PTR_ERR(cpu);
	l2 = of_clk_get_by_name(dev->of_node, "l2");
	if (IS_ERR(l2)) {
		ret = PTR_ERR(l2);
		goto put_cpu;
	}

	ceiling = clk_get_rate(cpu);
	cache_rate = clk_get_rate(l2);
	clk_put(l2);
	/* CPCCR permits CPU:L2 ratios of 1, 2, 3 or 4. Leave L2 and PLLs alone. */
	if (!cache_rate || !ceiling || ceiling % cache_rate ||
	    ceiling / cache_rate > 4 || ceiling % 1000) {
		ret = -EINVAL;
		goto put_cpu;
	}
	for (ratio = 1; ratio <= ceiling / cache_rate; ratio++) {
		rate = cache_rate * ratio;
		if (rate % 1000 || clk_round_rate(cpu, rate) != rate)
			continue;
		ret = dev_pm_opp_add(dev, rate, 0);
		if (ret)
			goto remove_opps;
	}
	if (dev_pm_opp_get_opp_count(dev) < 2) {
		ret = -ENODEV;
		goto remove_opps;
	}
	pdev = platform_device_register_simple("cpufreq-dt", -1, NULL, 0);
	if (IS_ERR(pdev)) {
		ret = PTR_ERR(pdev);
		goto remove_opps;
	}
	dev_info(dev, "CMCC-MINI S1I CPUFreq: boot %lu Hz, L2 %lu Hz\n", ceiling, cache_rate);
	goto put_cpu;

remove_opps:
	dev_pm_opp_remove_all_dynamic(dev);
put_cpu:
	clk_put(cpu);
	return ret;
}
device_initcall(minis1_cpufreq_init);
