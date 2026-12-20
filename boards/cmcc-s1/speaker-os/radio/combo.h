/* SPDX-License-Identifier: GPL-2.0-only */
#ifndef CMCC_S1_COMBO_H
#define CMCC_S1_COMBO_H

enum s1_combo { S1_UNKNOWN, S1_RTL8723DS, S1_AIC8800D80, S1_AIC8800D40N };

/* MMC has initialized all functions on this card before sdio_add_func().
 * Only function 1 may claim UART A. D80 also requires its BSP function. */
static inline enum s1_combo s1_combo_id(const struct sdio_func *wifi,
				       const struct sdio_func *bsp)
{
	if (wifi->num != 1)
		return S1_UNKNOWN;
	if (wifi->vendor == 0x024c &&
	    (wifi->device == 0xd723 || wifi->device == 0xd724))
		return S1_RTL8723DS;
	if (wifi->vendor != 0xc8a1 || wifi->class != SDIO_CLASS_WLAN)
		return S1_UNKNOWN;
	if (wifi->device == 0x0082 && bsp && bsp->num == 2 &&
	    bsp->class == SDIO_CLASS_WLAN && bsp->vendor == 0xc8a1 &&
	    bsp->device == 0x0182)
		return S1_AIC8800D80;
	/* aic8800_bsp/aicsdio.c: D40N, D40LN, D40WN. */
	if (wifi->device == 0x9084 || wifi->device == 0x9085 ||
	    wifi->device == 0x9086)
		return S1_AIC8800D40N;
	return S1_UNKNOWN;
}
#endif
