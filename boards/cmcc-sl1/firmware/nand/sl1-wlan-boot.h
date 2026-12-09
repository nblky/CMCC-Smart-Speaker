/* SPDX-License-Identifier: GPL-2.0-only */
#ifndef SL1_WLAN_BOOT_H
#define SL1_WLAN_BOOT_H

struct device;
int sl1_wlan_boot(struct device *dev);
int sl1_wmt_prepare_for_wlan(struct device *consumer);

#endif
