// SPDX-License-Identifier: GPL-2.0-only
/* Bluetooth H4 carried by channel 0 of the MT8167 STP multiplex. */
#include <linux/firmware.h>
#include <linux/jiffies.h>
#include <linux/hrtimer.h>
#include <linux/moduleparam.h>
#include <linux/platform_device.h>
#include <linux/workqueue.h>
#include <net/bluetooth/bluetooth.h>
#include <net/bluetooth/hci_core.h>
#include "../../bluetooth/hci_uart.h"
#include "sl1-btif.h"

/* Zero preserves the board-tested idle and initialization cadence. */
static unsigned int poll_us;
module_param(poll_us, uint, 0600);
MODULE_PARM_DESC(poll_us, "Bluetooth receive poll period in microseconds, 0 for jiffy scheduling");

struct sl1_hci {
	struct hci_uart h4;
	struct sl1_btif *btif;
	struct delayed_work work;
	struct hrtimer poll_timer;
	struct sk_buff_head queue;
	struct sk_buff *pending, *rx;
	unsigned long retry_at;
	unsigned int retries;
	bool active;
	u8 frame[4 + 4095 + 2];
};

static int sl1_hci_event(struct hci_dev *hdev, struct sk_buff *skb)
{
	struct {
		struct hci_event_hdr hdr;
		struct hci_ev_cmd_complete complete;
		struct hci_rp_read_local_commands rp;
	} __packed *evt = (void *)skb->data;

	/* This MT8167 ROM omits the LE Set Scan Enable and LE Create
	 * Connection bits. Linux uses them to enable the advertising reports
	 * and legacy LE Connection Complete events, including incoming links.
	 */
	if (test_bit(HCI_INIT, &hdev->flags) &&
	    hdev->manufacturer == 0x46 && hdev->hci_rev == 0x1352 &&
	    hdev->lmp_subver == 0x1012 && skb->len == sizeof(*evt) &&
	    evt->hdr.evt == HCI_EV_CMD_COMPLETE &&
	    evt->complete.opcode == cpu_to_le16(HCI_OP_READ_LOCAL_COMMANDS) &&
	    !evt->rp.status)
		evt->rp.commands[26] |= BIT(3) | BIT(4);

	return hci_recv_frame(hdev, skb);
}

static const struct h4_recv_pkt packets[] = {
	{ H4_RECV_ACL, .recv = hci_recv_frame },
	{ H4_RECV_SCO, .recv = hci_recv_frame },
	{ H4_RECV_EVENT, .recv = sl1_hci_event },
};

static int sl1_hci_read(struct sl1_hci *bt)
{
	const u8 *payload = NULL;
	size_t length;
	u8 ack;
	int ret = sl1_bt_receive(bt->btif, &payload, &length, &ack);

	if (ret)
		return ret;
	if (bt->pending && ack == bt->btif->tx_seq) {
		bt->btif->tx_seq = (ack + 1) & 7;
		kfree_skb(bt->pending);
		bt->pending = NULL;
	}
	if (length) {
		bt->rx = h4_recv_buf(&bt->h4, bt->rx, payload, length, packets, ARRAY_SIZE(packets));
		if (IS_ERR(bt->rx)) {
			ret = PTR_ERR(bt->rx);
			bt->rx = NULL;
		}
	}
	return ret;
}

static int sl1_hci_write(struct sl1_hci *bt)
{
	struct sk_buff *skb = bt->pending;
	int ret;

	if (skb) {
		if (time_before(jiffies, bt->retry_at))
			return 0;
		if (++bt->retries > 3)
			return -ETIMEDOUT;
	} else {
		skb = skb_dequeue(&bt->queue);
		if (!skb)
			return 0;
		bt->pending = skb;
		bt->retries = 0;
		bt->frame[4] = hci_skb_pkt_type(skb);
		ret = skb_copy_bits(skb, 0, bt->frame + 5, skb->len);
		if (ret)
			return ret;
	}
	bt->retry_at = jiffies + msecs_to_jiffies(250);
	return sl1_bt_send(bt->btif, bt->frame, 1 + skb->len);
}

static enum hrtimer_restart sl1_poll_timer(struct hrtimer *timer)
{
	struct sl1_hci *bt = container_of(timer, struct sl1_hci, poll_timer);

	if (READ_ONCE(bt->active))
		schedule_delayed_work(&bt->work, 0);
	return HRTIMER_NORESTART;
}

static void sl1_hci_work(struct work_struct *work)
{
	struct sl1_hci *bt = container_of(to_delayed_work(work), struct sl1_hci, work);
	int ret = 0;

	if (!READ_ONCE(bt->active))
		return;
	for (int i = 0; i < 32; i++) {
		ret = sl1_hci_read(bt);
		if (ret)
			break;
	}
	if (!ret || ret == -EAGAIN)
		ret = sl1_hci_write(bt);
	if (ret) {
		bt_dev_err(bt->h4.hdev, "BTIF/STP transport failed (%d)", ret);
		hci_reset_dev(bt->h4.hdev);
		return;
	}
	if (READ_ONCE(bt->active)) {
		unsigned int period = READ_ONCE(poll_us);

		if (period)
			hrtimer_start(&bt->poll_timer, ns_to_ktime(clamp(period, 75U, 10000U) * NSEC_PER_USEC), HRTIMER_MODE_REL);
		else
			schedule_delayed_work(&bt->work, msecs_to_jiffies(2));
	}
}

static int sl1_hci_open(struct hci_dev *hdev)
{
	struct sl1_hci *bt = hci_get_drvdata(hdev);
	int ret = sl1_bt_open(bt->btif);

	if (ret)
		return ret;
	WRITE_ONCE(bt->active, true);
	schedule_delayed_work(&bt->work, 0);
	return 0;
}

/* The SL1 NVRAM stores the public address in display order. */
static int sl1_hci_factory_setup(struct hci_dev *hdev, const struct firmware *fw)
{
	static const u8 template_addr[] = { 0, 0, 0x46, 0x81, 0x67, 1 };
	static const u8 mode = 5;
	const u8 *record = fw->data;
	struct hci_rp_read_bd_addr *reply;
	struct sk_buff *skb;
	bdaddr_t addr;
	u8 checksum = 0;
	int ret;

	if (fw->size != 66 || record[64] != 0xaa)
		return -EBADMSG;
	for (int i = 0; i < 64; i += 2)
		checksum = (u8)(checksum + record[i]) ^ record[i + 1];
	if (record[65] != checksum)
		return -EBADMSG;
	if (!memchr_inv(record, 0, sizeof(addr)) || !memchr_inv(record, 0xff, sizeof(addr)) ||
	    !memcmp(record, template_addr, sizeof(addr)))
		return -EADDRNOTAVAIL;
	baswap(&addr, (const bdaddr_t *)record);

	/* Follow the MT8167 vendor sequence before generic Linux HCI init. */
	const struct {
		u16 opcode;
		u8 length;
		const void *data;
	} commands[] = {
		{ HCI_OP_READ_BD_ADDR, 0, NULL },
		{ 0xfc1a, sizeof(addr), &addr },
		{ 0xfc79, 6, record + 12 },	/* Radio */
		{ 0xfc93, 3, record + 27 },	/* TxPWOffset */
		{ 0xfc7a, 7, record + 18 },	/* Sleep */
		{ HCI_OP_RESET, 0, NULL },
		{ 0xfcbe, sizeof(mode), &mode },
	};

	for (size_t i = 0; i < ARRAY_SIZE(commands); i++) {
		ret = __hci_cmd_sync_status(hdev, commands[i].opcode, commands[i].length,
					    commands[i].data, HCI_INIT_TIMEOUT);
		if (ret) {
			bt_dev_err(hdev, "factory opcode %#06x failed (%d)", commands[i].opcode, ret);
			return ret < 0 ? ret : -bt_to_errno(ret);
		}
	}
	skb = __hci_cmd_sync(hdev, HCI_OP_READ_BD_ADDR, 0, NULL, HCI_INIT_TIMEOUT);
	if (IS_ERR(skb))
		return PTR_ERR(skb);
	reply = (void *)skb->data;
	ret = -EPROTO;
	if (skb->len == sizeof(*reply) && !reply->status)
		ret = bacmp(&reply->bdaddr, &addr) ? -EADDRNOTAVAIL : 0;
	kfree_skb(skb);
	return ret;
}

static int sl1_hci_setup(struct hci_dev *hdev)
{
	struct sl1_hci *bt = hci_get_drvdata(hdev);
	const struct firmware *fw;
	int ret;

	ret = request_firmware_direct(&fw, "sl1/BT_Addr", bt->btif->dev);
	if (!ret) {
		ret = sl1_hci_factory_setup(hdev, fw);
		release_firmware(fw);
	}
	if (ret)
		bt_dev_err(hdev, "factory Bluetooth setup failed (%d)", ret);
	else
		bt_dev_info(hdev, "factory radio configured, public address verified");
	return ret;
}

static int sl1_hci_close(struct hci_dev *hdev)
{
	struct sl1_hci *bt = hci_get_drvdata(hdev);

	WRITE_ONCE(bt->active, false);
	hrtimer_cancel(&bt->poll_timer);
	cancel_delayed_work_sync(&bt->work);
	hrtimer_cancel(&bt->poll_timer);
	skb_queue_purge(&bt->queue);
	kfree_skb(bt->pending);
	bt->pending = NULL;
	kfree_skb(bt->rx);
	bt->rx = NULL;
	return sl1_bt_close(bt->btif);
}

static int sl1_hci_send(struct hci_dev *hdev, struct sk_buff *skb)
{
	struct sl1_hci *bt = hci_get_drvdata(hdev);

	if (skb->len + 1 > 4095)
		return -EMSGSIZE;
	if (!READ_ONCE(bt->active))
		return -ENETDOWN;
	skb_queue_tail(&bt->queue, skb);
	/* The polling paths use schedule_delayed_work on the same queue. */
	mod_delayed_work(system_percpu_wq, &bt->work, 0);
	return 0;
}

static void sl1_hci_release(void *data)
{
	struct hci_dev *hdev = data;

	hci_unregister_dev(hdev);
	hci_free_dev(hdev);
}

int sl1_hci_register(struct sl1_btif *btif)
{
	struct hci_dev *hdev = hci_alloc_dev_priv(sizeof(struct sl1_hci));
	struct sl1_hci *bt;
	int ret;

	if (!hdev)
		return -ENOMEM;
	bt = hci_get_priv(hdev);
	bt->h4.hdev = hdev;
	bt->btif = btif;
	skb_queue_head_init(&bt->queue);
	INIT_DELAYED_WORK(&bt->work, sl1_hci_work);
	hrtimer_setup(&bt->poll_timer, sl1_poll_timer, CLOCK_MONOTONIC, HRTIMER_MODE_REL);
	hci_set_drvdata(hdev, bt);
	hdev->bus = HCI_UART;
	hdev->open = sl1_hci_open;
	hdev->close = sl1_hci_close;
	hdev->setup = sl1_hci_setup;
	hci_set_quirk(hdev, HCI_QUIRK_NON_PERSISTENT_SETUP);
	hdev->send = sl1_hci_send;
	SET_HCIDEV_DEV(hdev, btif->dev);
	ret = hci_register_dev(hdev);
	if (ret) {
		hci_free_dev(hdev);
		return ret;
	}
	return devm_add_action_or_reset(btif->dev, sl1_hci_release, hdev);
}
