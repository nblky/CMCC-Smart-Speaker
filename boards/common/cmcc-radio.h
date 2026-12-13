/* SPDX-License-Identifier: GPL-2.0-only */
#ifndef _LINUX_CMCC_RADIO_H
#define _LINUX_CMCC_RADIO_H

#include <linux/if_ether.h>
#include <linux/types.h>

struct device;

/* Addresses are always in display order until they reach the UART config. */
struct cmcc_radio {
	u8 wifi[ETH_ALEN];
	u8 bt[ETH_ALEN];
};

int cmcc_factory_read(struct cmcc_radio *radio);
bool cmcc_parse_mac(const u8 *data, size_t len, u8 *addr);
int cmcc_radio_prepare(struct device *dev, bool need_bt);
void cmcc_wifi_address(u8 *efuse);
bool cmcc_bt_address(u8 *addr);

#endif
