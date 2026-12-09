/* SPDX-License-Identifier: GPL-2.0-only */
#ifndef SL1_BTIF_H
#define SL1_BTIF_H

#include <linux/mutex.h>
struct sl1_hci;
struct sl1_btif {
	struct device *dev;
	void __iomem *base;
	struct regmap *infracfg;
	phys_addr_t emi_base;
	struct clk *clock;
	struct mutex lock;
	bool mode_switch_sent;
	bool wlan_prepared;
	u8 tx_seq;
	u8 rx_ack;
	bool bt_open;
	u8 rx_frame[4 + 4095 + 2];
};

int sl1_bt_open(struct sl1_btif *btif);
int sl1_bt_close(struct sl1_btif *btif);
int sl1_bt_send(struct sl1_btif *btif, u8 *frame, size_t length);
int sl1_bt_receive(struct sl1_btif *btif, const u8 **payload, size_t *length, u8 *ack);
int sl1_hci_register(struct sl1_btif *btif);

#endif
