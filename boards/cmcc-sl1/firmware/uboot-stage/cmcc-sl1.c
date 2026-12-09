// SPDX-License-Identifier: GPL-2.0
/*
 * Copyright (C) 2019 BayLibre SAS
 */

#include <asm/io.h>
#include <clk.h>
#include <dm.h>
#include <dm/uclass.h>
#include <dt-bindings/clock/mt8516-clk.h>
#include <linux/bitops.h>
#include <net.h>

#define CMCC_CPU_CLK_MUX ((void __iomem *)0x10001000UL)
#define CMCC_CPU_CLK_SEL GENMASK(3, 2)
#define CMCC_CPU_CLK_ARMPLL BIT(2)
#ifdef CMCC_SL1_ARMPLL_747
#define CMCC_CPU_BOOT_RATE 747500000UL
#else
#define CMCC_CPU_BOOT_RATE 598000000UL
#endif

/* The CMCC SL1 routes MUSB as active-low MT_SYSIRQ 72. */
#define CMCC_SYSIRQ_POL2  ((void __iomem *)0x10200628UL)
#define CMCC_USB_POLARITY BIT(8)

static int cmcc_cpu_clock_init(void)
{
	struct clk armpll = { .id = CLK_APMIXED_ARMPLL };
	ulong rate;
	int ret;

	/* Keep the running clock selected during warm handoffs. */
	if (readl(CMCC_CPU_CLK_MUX) & CMCC_CPU_CLK_SEL)
		return 0;

	ret = uclass_get_device_by_driver(UCLASS_CLK,
					 DM_DRIVER_GET(mtk_clk_apmixedsys),
					 &armpll.dev);
	if (ret)
		return ret;

	/* Program the ARMPLL while the CPU is still on the crystal. */
	rate = clk_set_rate(&armpll, CMCC_CPU_BOOT_RATE);
	if (IS_ERR_VALUE(rate))
		return (long)rate;

	ret = clk_enable(&armpll);
	if (ret)
		return ret;

	/* The MT8516 U-Boot clock driver does not expose this CPU mux. */
	clrsetbits_le32(CMCC_CPU_CLK_MUX, CMCC_CPU_CLK_SEL, CMCC_CPU_CLK_ARMPLL);
	if ((readl(CMCC_CPU_CLK_MUX) & CMCC_CPU_CLK_SEL) != CMCC_CPU_CLK_ARMPLL) {
		clk_disable(&armpll);
		return -EIO;
	}

	return 0;
}

int board_late_init(void)
{
	struct udevice *dev;
	u32 polarity = CMCC_USB_POLARITY;
	u32 readback;
	int ret;

	ret = cmcc_cpu_clock_init();
	if (ret)
		printf("CMCC SL1 CPU clock: could not select ARMPLL (%d)\n", ret);

#ifdef CMCC_SL1_NAND
	/* Stock MT_SYSIRQ lines 86 (BCH) and 87 (NFI) are active-low. */
	polarity |= BIT(22) | BIT(23);
#endif
	setbits_le32(CMCC_SYSIRQ_POL2, polarity);
	readback = readl(CMCC_SYSIRQ_POL2);
	if ((readback & polarity) != polarity)
		printf("CMCC SL1 SYSIRQ polarity: read %#x, expected mask %#x\n",
		       readback, polarity);

#ifdef CMCC_SL1_WLAN_IRQ
	/* SL1's on-chip WLAN drives SYSIRQ 196 active low. */
	void __iomem *wlan_pol = (void __iomem *)0x10200638UL;
	setbits_le32(wlan_pol, BIT(4));
	if (!(readl(wlan_pol) & BIT(4)))
		printf("CMCC SL1 WLAN SYSIRQ polarity did not latch\n");
#endif

#ifdef CMCC_SL1_AUDIO_IRQ
	/* The AFE asserts SYSIRQ 120 low. Set the inverter before Linux unmasks it. */
	void __iomem *afe_pol = (void __iomem *)0x1020062cUL;
	setbits_le32(afe_pol, BIT(24));
	if (!(readl(afe_pol) & BIT(24)))
		printf("CMCC SL1 audio SYSIRQ polarity did not latch\n");
#endif

	if (CONFIG_IS_ENABLED(USB_GADGET)) {
		ret = uclass_get_device(UCLASS_USB_GADGET_GENERIC, 0, &dev);
		if (ret) {
			pr_err("%s: Cannot find USB device\n", __func__);
			return ret;
		}
	}

	if (CONFIG_IS_ENABLED(USB_ETHER))
		usb_ether_init();

	return 0;
}
