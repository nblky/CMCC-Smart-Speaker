// SPDX-License-Identifier: GPL-2.0-only
/* PIO diagnostics for the MT8167 connectivity management transport. */
#include <linux/clk.h>
#include <linux/crc16.h>
#include <linux/delay.h>
#include <linux/export.h>
#include <linux/firmware.h>
#include <linux/io.h>
#include <linux/iopoll.h>
#include <linux/mfd/syscon.h>
#include <linux/module.h>
#include <linux/mutex.h>
#include <linux/of.h>
#include <linux/of_platform.h>
#include <linux/of_reserved_mem.h>
#include <linux/platform_device.h>
#include <linux/regmap.h>
#include <linux/sizes.h>
#include <linux/unaligned.h>
#include "sl1-wlan-boot.h"

#define BTIF_DATA		0x00
#define BTIF_IER		0x04
#define BTIF_FIFO_CTRL		0x08
#define BTIF_FAKE_LCR		0x0c
#define BTIF_LSR		0x14
#define BTIF_DMA		0x4c
#define BTIF_TRIGGER		0x60
#define BTIF_WAKE		0x64
#define BTIF_HANDSHAKE		0x6c
#define BTIF_CLEAR_FIFOS	(BIT(1) | BIT(2))
#define BTIF_RX_READY		BIT(0)
#define BTIF_TX_THRESHOLD	BIT(5)
#define BTIF_TX_EMPTY		BIT(6)
#define BTIF_DMA_AUTORESET	BIT(2)
#define BTIF_RX_TRIGGER_ONE	BIT(4)
#define BTIF_TX_TRIGGER_EIGHT	BIT(3)
#define BTIF_LOOPBACK		BIT(7)
#define BTIF_NEW_HANDSHAKE	BIT(0)
#define BTIF_TRIGGERS		(BTIF_RX_TRIGGER_ONE | BTIF_TX_TRIGGER_EIGHT)

#define STP_BT_CHANNEL		0
#define STP_WMT_CHANNEL		4
#define STP_HEADER_SIZE		4
#define STP_CRC_SIZE		2
#define STP_MAX_PAYLOAD		0xfff
#define WMT_REGISTER_HVR	0x80000000
#define WMT_REGISTER_FVR	0x80000004
#define WMT_REGISTER_HCR	0x80000008
#define WMT_PATCH_RAM_ENABLE	0x02090240
#define WMT_PATCH_RAM_ADDRESS	0x020904c8
#define WMT_DLM_POWER		0x80100060
#define WMT_MCU_CLOCK_ENABLE	0x80000334
#define WMT_MCU_CLOCK_SELECT	0x8000010c
#define WMT_PATCH_HEADER_SIZE	28
#define WMT_PATCH_INFO_OFFSET	24
#define WMT_PATCH_FRAGMENT_SIZE	1000
#define WMT_PATCH_FRAGMENT_FIRST	1
#define WMT_PATCH_FRAGMENT_MIDDLE	2
#define WMT_PATCH_FRAGMENT_LAST		3
#define CONN_EMI_ADDR_MASK	GENMASK(11, 0)
#define CONN_EMI_ENABLE		BIT(12)
#define CONN_EMI_REMAP		0x320

#include "sl1-btif.h"


static const u8 wmt_stp_event[] = { 0x02, 0x04, 0x06, 0x00, 0x00, 0x04 };
static const u8 wmt_wake_event[] = { 0x02, 0x03, 0x02, 0x00, 0x00, 0x03 };

static void sl1_btif_flush(void __iomem *base)
{
	writel(BTIF_CLEAR_FIFOS, base + BTIF_FIFO_CTRL);
	writel(0, base + BTIF_FIFO_CTRL);
}

static int sl1_btif_begin(struct sl1_btif *btif, u32 trigger)
{
	void __iomem *base = btif->base;
	int ret = clk_prepare_enable(btif->clock);

	if (ret)
		return ret;

	writel(0, base + BTIF_FAKE_LCR);
	writel(0, base + BTIF_IER);
	writel(BTIF_DMA_AUTORESET, base + BTIF_DMA);
	writel(readl(base + BTIF_HANDSHAKE) | BTIF_NEW_HANDSHAKE,
	       base + BTIF_HANDSHAKE);
	if (!btif->mode_switch_sent)
		sl1_btif_flush(base);
	writel(BTIF_TRIGGERS | trigger, base + BTIF_TRIGGER);
	return 0;
}

static void sl1_btif_end(struct sl1_btif *btif)
{
	writel(BTIF_TRIGGERS, btif->base + BTIF_TRIGGER);
	if (!btif->mode_switch_sent)
		sl1_btif_flush(btif->base);
	clk_disable_unprepare(btif->clock);
}

static int sl1_btif_send(void __iomem *base, const u8 *tx, size_t tx_len)
{
	size_t count;
	u32 lsr;
	int ret;

	while (tx_len) {
		ret = readl_poll_timeout(base + BTIF_LSR, lsr,
					 lsr & (BTIF_TX_EMPTY | BTIF_TX_THRESHOLD), 10, 20000);
		if (ret)
			return ret;

		/* TX can accept the full FIFO when idle, or 8 at the threshold. */
		count = min_t(size_t, tx_len, lsr & BTIF_TX_EMPTY ? 16 : 8);
		tx_len -= count;
		while (count--)
			writeb(*tx++, base + BTIF_DATA);
	}

	return 0;
}

static int sl1_btif_receive(void __iomem *base, u8 *rx, size_t rx_len,
			    size_t *received, unsigned int first_timeout)
{
	u32 lsr;
	int ret;

	while (*received < rx_len) {
		ret = readl_poll_timeout(base + BTIF_LSR, lsr, lsr & BTIF_RX_READY,
					 10, *received ? 20000 : first_timeout);
		if (ret)
			return ret;
		rx[(*received)++] = readb(base + BTIF_DATA);
	}

	return 0;
}

static ssize_t loopback_show(struct device *dev, struct device_attribute *attr,
			     char *buf)
{
	struct sl1_btif *btif = dev_get_drvdata(dev);
	static const u8 pattern[] = { 0x00, 0xff, 0x55, 0xaa, 0x24, 0xdb, 0x81, 0x7e };
	u8 rx[sizeof(pattern)];
	size_t received = 0;
	int ret;

	guard(mutex)(&btif->lock);
	if (btif->bt_open)
		return -EBUSY;
	ret = sl1_btif_begin(btif, BTIF_LOOPBACK);
	if (ret)
		return ret;

	ret = sl1_btif_send(btif->base, pattern, sizeof(pattern));
	if (!ret)
		ret = sl1_btif_receive(btif->base, rx, sizeof(rx), &received, 250000);
	sl1_btif_end(btif);
	if (ret || memcmp(pattern, rx, sizeof(rx)))
		return sysfs_emit(buf, "loopback failed (%d), received %zu bytes: %*ph\n",
				  ret, received, (int)received, rx);
	return sysfs_emit(buf, "loopback passed: %*ph\n", (int)received, rx);
}
static DEVICE_ATTR_ADMIN_RO(loopback);

static int sl1_btif_read_frame(void __iomem *base, u8 *rx, size_t capacity,
			      size_t *received, unsigned int first_timeout,
			      bool full_mode, u8 channel)
{
	const size_t header = STP_HEADER_SIZE, crc = STP_CRC_SIZE;
	size_t payload;
	int ret;

	*received = 0;
	ret = sl1_btif_receive(base, rx, header, received, first_timeout);
	if (ret)
		return ret;
	if (!(rx[0] & BIT(7)))
		return -EPROTO;
	if (full_mode && rx[3] != (u8)(rx[0] + rx[1] + rx[2]))
		return -EBADMSG;

	payload = ((rx[1] & 0xf) << 8) | rx[2];
	/* Full mode sends standalone ACKs with a header and no payload or CRC. */
	if (full_mode && !payload && !rx[1])
		return 0;
	if (!full_mode && (rx[1] >> 4) != channel)
		return -EPROTO;
	if (payload > capacity - header - crc)
		return -EMSGSIZE;
	ret = sl1_btif_receive(base, rx, header + payload + crc, received, first_timeout);
	if (ret)
		return ret;
	if (full_mode && crc16(0, rx + header, payload) != get_unaligned_le16(rx + header + payload))
		return -EBADMSG;
	return 0;
}

static void sl1_btif_pulse_wake(void __iomem *base)
{
	/* Follow the MT8167 BSP's low-to-high wake pulse. */
	writel(0, base + BTIF_WAKE);
	usleep_range(128, 160);
	writel(1, base + BTIF_WAKE);
}

static ssize_t wmt_stp_query_show(struct device *dev, struct device_attribute *attr,
				  char *buf)
{
	struct sl1_btif *btif = dev_get_drvdata(dev);
	/* STP mandatory-mode header, WMT query STP options, and zero CRC. */
	static const u8 query[] = {
		0x80, 0x40, 0x05, 0x00, 0x01, 0x04, 0x01, 0x00, 0x04, 0x00, 0x00,
	};
	const char *phase = "wake";
	bool woke = false;
	u8 rx[16];
	size_t received = 0;
	int ret;

	guard(mutex)(&btif->lock);
	if (btif->mode_switch_sent)
		return -EBUSY;
	ret = sl1_btif_begin(btif, 0);
	if (ret)
		return ret;

	sl1_btif_pulse_wake(btif->base);
	ret = sl1_btif_read_frame(btif->base, rx, sizeof(rx), &received, 30000, false, STP_WMT_CHANNEL);
	if (!ret && received == 12 && !memcmp(rx + 4, wmt_wake_event, sizeof(wmt_wake_event)))
		woke = true;
	else if (ret != -ETIMEDOUT || received)
		goto out;

	phase = "query";
	for (int attempt = 0; attempt < 2; attempt++) {
		received = 0;
		ret = sl1_btif_send(btif->base, query, sizeof(query));
		if (ret)
			break;
		ret = sl1_btif_read_frame(btif->base, rx, sizeof(rx), &received, 250000, false, STP_WMT_CHANNEL);
		if (ret || received != 12 || memcmp(rx + 4, wmt_wake_event, sizeof(wmt_wake_event)))
			break;
		woke = true;
	}
out:
	sl1_btif_end(btif);
	if (ret || received != sizeof(rx) ||
	    memcmp(rx + 4, wmt_stp_event, sizeof(wmt_stp_event)))
		return sysfs_emit(buf, "WMT %s failed (%d), wake event=%u, received %zu bytes: %*ph\n",
				  phase, ret ? ret : -EPROTO, woke, received, (int)received, rx);
	return sysfs_emit(buf, "WMT STP options: %4ph (wake event=%u)\n", rx + 10, woke);
}
static DEVICE_ATTR_ADMIN_RO(wmt_stp_query);

static int sl1_btif_set_full_mode(struct sl1_btif *btif)
{
	static const u8 set_mode[] = {
		0x80, 0x40, 0x09, 0x00, 0x01, 0x04, 0x05, 0x00,
		0x03, 0xdf, 0x0e, 0x68, 0x01, 0x00, 0x00,
	};
	static const u8 mode_event[] = { 0x02, 0x04, 0x02, 0x00, 0x00, 0x03 };
	u8 rx[16];
	size_t received = 0;
	int ret;

	sl1_btif_pulse_wake(btif->base);
	ret = sl1_btif_read_frame(btif->base, rx, sizeof(rx), &received, 30000, false, STP_WMT_CHANNEL);
	if (ret != -ETIMEDOUT || received) {
		if (ret || received != 12 || memcmp(rx + 4, wmt_wake_event, sizeof(wmt_wake_event)))
			return ret ?: -EPROTO;
	}

	ret = sl1_btif_send(btif->base, set_mode, sizeof(set_mode));
	if (ret)
		return ret;
	btif->mode_switch_sent = true;
	ret = sl1_btif_read_frame(btif->base, rx, sizeof(rx), &received, 250000, false, STP_WMT_CHANNEL);
	if (ret || received != 12 || memcmp(rx + 4, mode_event, sizeof(mode_event)))
		return ret ?: -EPROTO;

	btif->tx_seq = 0;
	btif->rx_ack = 7;
	msleep(10);
	return 0;
}

static int sl1_stp_write(struct sl1_btif *btif, u8 channel, u8 *tx, size_t length)
{
	tx[0] = 0x80 | (btif->tx_seq << 3) | btif->rx_ack;
	tx[1] = (channel << 4) | (length >> 8);
	tx[2] = length & 0xff;
	tx[3] = tx[0] + tx[1] + tx[2];
	put_unaligned_le16(crc16(0, tx + STP_HEADER_SIZE, length), tx + STP_HEADER_SIZE + length);
	return sl1_btif_send(btif->base, tx, STP_HEADER_SIZE + length + STP_CRC_SIZE);
}

/* Sequence and ACK numbers belong to the link, including frames for other channels. */
static int sl1_stp_receive(struct sl1_btif *btif, unsigned int timeout,
			   size_t *length, u8 *ack)
{
	u8 *rx = btif->rx_frame;
	u8 reply[STP_HEADER_SIZE] = {};
	size_t received;
	u8 seq;
	int ret;

	*length = 0;
	ret = sl1_btif_read_frame(btif->base, rx, sizeof(btif->rx_frame), &received,
				   timeout, true, 0);
	if (ret)
		return ret;
	*ack = rx[0] & 7;
	if (received == STP_HEADER_SIZE)
		return 0;
	seq = (rx[0] >> 3) & 7;
	if (seq != btif->rx_ack && seq != ((btif->rx_ack + 1) & 7))
		return -EPROTO;
	reply[0] = reply[3] = 0x80 | seq;
	ret = sl1_btif_send(btif->base, reply, sizeof(reply));
	if (ret || seq == btif->rx_ack)
		return ret;
	btif->rx_ack = seq;
	*length = received - STP_HEADER_SIZE - STP_CRC_SIZE;
	return 0;
}

/* One command in flight, with an ACK for each received full-mode frame. */
static int sl1_stp_exchange(struct sl1_btif *btif, u8 channel, u8 *tx, size_t length,
			    u8 *event, size_t event_len, size_t *full_len)
{
	u8 *rx = btif->rx_frame;
	u8 *payload = tx + STP_HEADER_SIZE;
	u8 seq = btif->tx_seq;
	bool acked = false;
	int ret;

	ret = sl1_stp_write(btif, channel, tx, length);
	if (ret)
		return ret;

	for (int attempt = 0; attempt < 32; attempt++) {
		u8 ack;
		size_t n;

		/* RF calibration can finish several seconds after the STP ACK. */
		ret = sl1_stp_receive(btif,
				      channel == STP_WMT_CHANNEL && payload[1] == 0x14 ? 5000000 : 500000,
				      &n, &ack);
		if (ret)
			break;
		acked |= ack == seq;
		if (!n || (rx[1] >> 4) != channel)
			continue;
		if (!acked || (full_len ? n < event_len : n != event_len)) {
			ret = -EPROTO;
			break;
		}
		btif->tx_seq = (seq + 1) & 7;
		if (full_len)
			*full_len = n;
		memcpy(event, rx + STP_HEADER_SIZE, event_len);
		return 0;
	}

	dev_err(btif->dev, "STP channel %u op %#x seq %u failed (%d), ACK %u LSR %#x\n",
		channel, payload[1], seq, ret ?: -ETIMEDOUT, acked,
		readl(btif->base + BTIF_LSR));
	return ret ?: -ETIMEDOUT;
}

static int sl1_wmt_command(struct sl1_btif *btif, const u8 *cmd, size_t length,
			   u8 *event, size_t event_len)
{
	u8 tx[STP_HEADER_SIZE + 20 + STP_CRC_SIZE];

	memcpy(tx + STP_HEADER_SIZE, cmd, length);
	return sl1_stp_exchange(btif, STP_WMT_CHANNEL, tx, length, event, event_len, NULL);
}

static ssize_t wmt_stp_full_show(struct device *dev, struct device_attribute *attr,
				 char *buf)
{
	struct sl1_btif *btif = dev_get_drvdata(dev);
	static const u8 query[] = { 0x01, 0x04, 0x01, 0x00, 0x04 };
	u8 event[10];
	u32 lsr;
	int ret;

	guard(mutex)(&btif->lock);
	if (btif->mode_switch_sent)
		return -EBUSY;
	ret = sl1_btif_begin(btif, 0);
	if (ret)
		return ret;
	ret = sl1_btif_set_full_mode(btif);
	if (!ret)
		ret = sl1_wmt_command(btif, query, sizeof(query), event, sizeof(event));
	if (!ret && memcmp(event, wmt_stp_event, sizeof(wmt_stp_event)))
		ret = -EPROTO;
	if (!ret)
		ret = readl_poll_timeout(btif->base + BTIF_LSR, lsr, lsr & BTIF_TX_EMPTY, 10, 20000);
	sl1_btif_end(btif);
	if (ret)
		return sysfs_emit(buf, "WMT STP full mode failed (%d)\n", ret);
	return sysfs_emit(buf, "WMT STP full mode: %4ph\n", event + sizeof(wmt_stp_event));
}
static DEVICE_ATTR_ADMIN_RO(wmt_stp_full);

static int sl1_wmt_expect(struct sl1_btif *btif, const u8 *cmd, size_t length,
			  const u8 *expected, size_t event_len)
{
	u8 event[8];
	int ret;

	ret = sl1_wmt_command(btif, cmd, length, event, event_len);
	if (!ret && memcmp(event, expected, event_len)) {
		dev_err(btif->dev, "WMT op %#x returned %*ph\n",
			cmd[1], (int)event_len, event);
		ret = -EREMOTEIO;
	}
	return ret;
}

static int sl1_wmt_register(struct sl1_btif *btif, bool write, u32 addr,
			    u32 *value, u32 mask)
{
	static const u8 write_event[] = { 0x02, 0x08, 0x04, 0, 0, 0, 0, 1 };
	static const u8 read_event[] = { 0x02, 0x08, 0x0c, 0, 0, 0, 0, 1 };
	u8 cmd[20] = { 0x01, 0x08, 0x10, 0, write ? 1 : 2, 1, 0, 1 };
	u8 event[16];
	int ret;

	put_unaligned_le32(addr, cmd + 8);
	put_unaligned_le32(write ? *value : 0, cmd + 12);
	put_unaligned_le32(mask, cmd + 16);
	if (write)
		return sl1_wmt_expect(btif, cmd, sizeof(cmd), write_event, sizeof(write_event));

	ret = sl1_wmt_command(btif, cmd, sizeof(cmd), event, sizeof(event));
	if (ret)
		return ret;
	if (memcmp(event, read_event, sizeof(read_event)) || get_unaligned_le32(event + 8) != addr) {
		dev_err(btif->dev, "WMT register %#x returned %16ph\n", addr, event);
		return -EREMOTEIO;
	}
	*value = get_unaligned_le32(event + 12);
	return 0;
}

static int sl1_wmt_write(struct sl1_btif *btif, u32 addr, u32 value, u32 mask)
{
	return sl1_wmt_register(btif, true, addr, &value, mask);
}

static int sl1_wmt_download(struct sl1_btif *btif, const struct firmware *fw)
{
	static const u8 fragment_event[] = { 0x02, 0x01, 0x01, 0, 0 };
	static const u8 reset[] = { 0x01, 0x07, 0x01, 0, 0x04 };
	static const u8 reset_event[] = { 0x02, 0x07, 0x01, 0, 0 };
	u32 addr = get_unaligned_le32(fw->data + WMT_PATCH_INFO_OFFSET) & ~0xffU;
	u8 tx[STP_HEADER_SIZE + 5 + WMT_PATCH_FRAGMENT_SIZE + STP_CRC_SIZE];
	u8 event[sizeof(fragment_event)];
	u8 *cmd = tx + STP_HEADER_SIZE;
	size_t length;
	int ret;

	ret = sl1_wmt_write(btif, WMT_PATCH_RAM_ENABLE, 0, ~0U);
	if (ret)
		return ret;
	ret = sl1_wmt_write(btif, WMT_PATCH_RAM_ADDRESS, addr, ~0U);
	if (ret)
		return ret;

	dev_info(btif->dev, "WMT loading %zu bytes to %#010x\n",
		 fw->size - WMT_PATCH_HEADER_SIZE, addr);
	cmd[0] = 0x01;
	cmd[1] = 0x01;
	for (size_t offset = WMT_PATCH_HEADER_SIZE; offset < fw->size; offset += length) {
		length = min_t(size_t, WMT_PATCH_FRAGMENT_SIZE, fw->size - offset);
		put_unaligned_le16(1 + length, cmd + 2);
		if (offset + length == fw->size)
			cmd[4] = WMT_PATCH_FRAGMENT_LAST;
		else if (offset == WMT_PATCH_HEADER_SIZE)
			cmd[4] = WMT_PATCH_FRAGMENT_FIRST;
		else
			cmd[4] = WMT_PATCH_FRAGMENT_MIDDLE;
		memcpy(cmd + 5, fw->data + offset, length);
		ret = sl1_stp_exchange(btif, STP_WMT_CHANNEL, tx, 5 + length, event, sizeof(event), NULL);
		if (ret || memcmp(event, fragment_event, sizeof(event))) {
			if (!ret)
				dev_err(btif->dev, "WMT patch event %5ph\n", event);
			dev_err(btif->dev, "WMT patch stopped at file offset %zu\n", offset);
			return ret ?: -EREMOTEIO;
		}
	}

	return sl1_wmt_expect(btif, reset, sizeof(reset), reset_event, sizeof(reset_event));
}

static const char * const sl1_wmt_patches[] = {
	"ROMv2_lm_patch_1_1_hdr.bin",
	"ROMv2_lm_patch_1_0_hdr.bin",
};

static int sl1_btif_map_shared_emi(struct sl1_btif *btif)
{
	const u32 mask = CONN_EMI_ENABLE | CONN_EMI_ADDR_MASK;
	u32 mapping = CONN_EMI_ENABLE | (btif->emi_base >> 20);
	u32 before, after;
	int ret;

	ret = regmap_read(btif->infracfg, CONN_EMI_REMAP, &before);
	if (ret)
		return ret;
	ret = regmap_update_bits(btif->infracfg, CONN_EMI_REMAP, mask, mapping);
	if (ret)
		return ret;
	ret = regmap_read(btif->infracfg, CONN_EMI_REMAP, &after);
	if (ret)
		return ret;
	dev_info(btif->dev, "CONN EMI base %pa remap %#010x -> %#010x\n",
		 &btif->emi_base, before, after);
	return (after & mask) == mapping ? 0 : -EIO;
}

static int sl1_wmt_run_patch(struct sl1_btif *btif, const struct firmware * const *patches)
{
	u32 chip, hw, rom;
	int ret;

	ret = sl1_btif_set_full_mode(btif);
	if (ret)
		return ret;
	ret = sl1_wmt_register(btif, false, WMT_REGISTER_HCR, &chip, 0xffff);
	if (ret)
		return ret;
	ret = sl1_wmt_register(btif, false, WMT_REGISTER_HVR, &hw, 0xffff);
	if (ret)
		return ret;
	ret = sl1_wmt_register(btif, false, WMT_REGISTER_FVR, &rom, 0xffff);
	if (ret)
		return ret;

	dev_info(btif->dev, "WMT chip %#06x hardware %#06x ROM %#06x\n", chip, hw, rom);
	if (chip != 0x8167)
		return -ENODEV;
	for (int i = 0; i < ARRAY_SIZE(sl1_wmt_patches); i++) {
		if (patches[i]->data[23] != (rom & 0xff))
			return -ENOEXEC;
	}

	/* Bring up the MCU data RAM using the MT8167 BSP's mask order. */
	ret = sl1_wmt_write(btif, WMT_DLM_POWER, 0, 0xf00);
	if (!ret)
		ret = sl1_wmt_write(btif, WMT_DLM_POWER, 0, 0xf0);
	if (!ret)
		ret = sl1_wmt_write(btif, WMT_DLM_POWER, 0, 0x08);
	if (ret)
		return ret;

	/* Match the BSP's 138.67 MHz MCU clock during patch download. */
	ret = sl1_wmt_write(btif, WMT_MCU_CLOCK_ENABLE, 0x10000, ~0U);
	if (!ret)
		ret = sl1_wmt_write(btif, WMT_MCU_CLOCK_SELECT, 0x844d59, ~0U);
	if (ret)
		return ret;

	for (int i = 0; i < ARRAY_SIZE(sl1_wmt_patches); i++) {
		ret = sl1_wmt_download(btif, patches[i]);
		if (ret)
			return ret;
		dev_info(btif->dev, "WMT patch %s applied\n", sl1_wmt_patches[i]);
	}

	ret = sl1_wmt_write(btif, WMT_MCU_CLOCK_SELECT, 0x844d00, ~0U);
	if (!ret)
		ret = sl1_wmt_write(btif, WMT_MCU_CLOCK_ENABLE, 0, ~0U);
	return ret;
}

static int sl1_wmt_prepare_radio(struct sl1_btif *btif)
{
	u8 tx[STP_HEADER_SIZE + 5 + STP_CRC_SIZE] = {
		[STP_HEADER_SIZE] = 1, 0x14, 1, 0, 1
	};
	u8 event[6];
	size_t length;
	/* Antenna mode 1 from this board's stock WMT_SOC.cfg. */
	static const u8 set_antenna[] = { 1, 0x10, 2, 0, 1, 1 };
	static const u8 configured[] = { 2, 0x10, 1, 0, 0 };
	int ret;

	ret = sl1_stp_exchange(btif, STP_WMT_CHANNEL, tx, 5, event, sizeof(event), &length);
	if (ret)
		return ret;
	dev_info(btif->dev, "WMT RF calibration event (%zu bytes) %6ph\n", length, event);
	if (event[0] != 2 || event[1] != 0x14 ||
	    get_unaligned_le16(event + 2) != length - 4 || event[4] || event[5] != 1)
		return -EREMOTEIO;
	ret = sl1_wmt_expect(btif, set_antenna, sizeof(set_antenna), configured, sizeof(configured));
	if (!ret)
		dev_info(btif->dev, "WMT antenna mode 1 acknowledged\n");
	return ret;
}

static int sl1_wireless_start(struct device *dev, bool prepare_radio, bool start_wlan)
{
	struct sl1_btif *btif = dev_get_drvdata(dev);
	const struct firmware *patches[ARRAY_SIZE(sl1_wmt_patches)] = {};
	u32 lsr;
	int ret;

	guard(mutex)(&btif->lock);
	if (btif->wlan_prepared && prepare_radio && !start_wlan)
		return 0;
	if (btif->mode_switch_sent)
		return -EBUSY;

	/* The original launcher gets total count and sequence from byte 24. */
	for (int i = 0; i < ARRAY_SIZE(sl1_wmt_patches); i++) {
		ret = request_firmware(&patches[i], sl1_wmt_patches[i], dev);
		if (ret)
			goto release;
		if (patches[i]->size <= WMT_PATCH_HEADER_SIZE ||
		    patches[i]->data[WMT_PATCH_INFO_OFFSET] != (ARRAY_SIZE(sl1_wmt_patches) << 4 | (i + 1))) {
			ret = -EINVAL;
			goto release;
		}
	}

	ret = sl1_btif_map_shared_emi(btif);
	if (ret)
		goto release;
	ret = sl1_btif_begin(btif, 0);
	if (ret)
		goto release;
	ret = sl1_wmt_run_patch(btif, patches);
	if (!ret && prepare_radio)
		ret = sl1_wmt_prepare_radio(btif);
	if (!ret)
		ret = readl_poll_timeout(btif->base + BTIF_LSR, lsr, lsr & BTIF_TX_EMPTY, 10, 20000);
	sl1_btif_end(btif);
	if (ret)
		dev_err(dev, "WMT initialization failed: %d\n", ret);
	else if (start_wlan)
		ret = sl1_wlan_boot(dev);
	else if (prepare_radio)
		btif->wlan_prepared = true;

release:
	for (int i = 0; i < ARRAY_SIZE(sl1_wmt_patches); i++)
		release_firmware(patches[i]);
	return ret;
}

int sl1_wmt_prepare_for_wlan(struct device *consumer)
{
	struct device_node *node = of_parse_phandle(consumer->of_node, "cmcc,btif", 0);
	struct platform_device *pdev;
	int ret;

	if (!node)
		return -EINVAL;
	pdev = of_find_device_by_node(node);
	of_node_put(node);
	if (!pdev)
		return -EPROBE_DEFER;

	device_lock(&pdev->dev);
	if (!dev_get_drvdata(&pdev->dev))
		ret = -EPROBE_DEFER;
	else
		ret = sl1_wireless_start(&pdev->dev, true, false);
	device_unlock(&pdev->dev);
	put_device(&pdev->dev);
	return ret;
}

EXPORT_SYMBOL_GPL(sl1_wmt_prepare_for_wlan);

static ssize_t wmt_patch_store(struct device *dev, struct device_attribute *attr,
			       const char *buf, size_t count)
{
	int ret;

	if (!sysfs_streq(buf, "1"))
		return -EINVAL;
	ret = sl1_wireless_start(dev, false, false);
	return ret ? ret : count;
}
static DEVICE_ATTR_WO(wmt_patch);

static ssize_t wlan_boot_store(struct device *dev, struct device_attribute *attr,
			       const char *buf, size_t count)
{
	int ret;

	if (!sysfs_streq(buf, "1"))
		return -EINVAL;
	ret = sl1_wireless_start(dev, true, true);
	return ret ? ret : count;
}
static DEVICE_ATTR_WO(wlan_boot);

static int sl1_bt_function(struct sl1_btif *btif, bool enable)
{
	const u8 function[] = { 1, 6, 2, 0, 0, enable };
	static const u8 ok[] = { 2, 6, 1, 0, 0 };

	return sl1_wmt_expect(btif, function, sizeof(function), ok, sizeof(ok));
}

int sl1_bt_open(struct sl1_btif *btif)
{
	int ret = sl1_wireless_start(btif->dev, true, false);

	if (ret)
		return ret;
	guard(mutex)(&btif->lock);
	if (btif->bt_open)
		return -EBUSY;
	ret = sl1_btif_begin(btif, 0);
	if (ret)
		return ret;
	ret = sl1_bt_function(btif, true);
	if (ret)
		sl1_btif_end(btif);
	else
		btif->bt_open = true;
	return ret;
}

int sl1_bt_close(struct sl1_btif *btif)
{
	u32 lsr;
	int ret;

	guard(mutex)(&btif->lock);
	ret = sl1_bt_function(btif, false);
	readl_poll_timeout(btif->base + BTIF_LSR, lsr, lsr & BTIF_TX_EMPTY, 10, 20000);
	btif->bt_open = false;
	sl1_btif_end(btif);
	return ret;
}

/* The HCI worker owns the live STP session between open and close. */
int sl1_bt_send(struct sl1_btif *btif, u8 *frame, size_t length)
{
	return sl1_stp_write(btif, STP_BT_CHANNEL, frame, length);
}

int sl1_bt_receive(struct sl1_btif *btif, const u8 **payload, size_t *length, u8 *ack)
{
	u8 *rx = btif->rx_frame;
	int ret;

	if (!(readl(btif->base + BTIF_LSR) & BTIF_RX_READY))
		return -EAGAIN;
	ret = sl1_stp_receive(btif, 20000, length, ack);
	if (ret)
		return ret;
	if ((rx[1] >> 4) == STP_BT_CHANNEL)
		*payload = rx + STP_HEADER_SIZE;
	else
		*length = 0;
	return 0;
}

/* H4 Read Local Version Information over BT's STP channel on this board. */
static ssize_t bt_version_show(struct device *dev, struct device_attribute *attr, char *buf)
{
	struct sl1_btif *btif = dev_get_drvdata(dev);
	u8 function[] = { 1, 6, 2, 0, 0, 1 };
	static const u8 function_ok[] = { 2, 6, 1, 0, 0 };
	u8 tx[STP_HEADER_SIZE + 4 + STP_CRC_SIZE] = {
		[STP_HEADER_SIZE] = 1, 1, 0x10, 0
	};
	u8 event[15];
	u32 lsr;
	int ret, stop;

	guard(mutex)(&btif->lock);
	if (!btif->wlan_prepared)
		return -EAGAIN;
	if (btif->bt_open)
		return -EBUSY;
	ret = sl1_btif_begin(btif, 0);
	if (ret)
		return ret;
	ret = sl1_wmt_expect(btif, function, sizeof(function), function_ok, sizeof(function_ok));
	if (!ret) {
		ret = sl1_stp_exchange(btif, STP_BT_CHANNEL, tx, 4, event, sizeof(event), NULL);
		if (!ret && (event[0] != 4 || event[1] != 0x0e || event[2] != 12 ||
			     get_unaligned_le16(event + 4) != 0x1001 || event[6]))
			ret = -EPROTO;
		function[5] = 0;
		stop = sl1_wmt_expect(btif, function, sizeof(function), function_ok, sizeof(function_ok));
		if (stop)
			dev_err(dev, "BT function disable failed: %d\n", stop);
		if (!ret)
			ret = stop;
	}
	stop = readl_poll_timeout(btif->base + BTIF_LSR, lsr, lsr & BTIF_TX_EMPTY, 10, 20000);
	sl1_btif_end(btif);
	if (ret || stop)
		return ret ?: stop;
	return sysfs_emit(buf, "HCI=%u revision=%#x LMP=%u manufacturer=%#x subversion=%#x\n",
			  event[7], get_unaligned_le16(event + 8), event[10],
			  get_unaligned_le16(event + 11), get_unaligned_le16(event + 13));
}
static DEVICE_ATTR_ADMIN_RO(bt_version);

static struct attribute *sl1_btif_attrs[] = {
	&dev_attr_bt_version.attr,
	&dev_attr_loopback.attr,
	&dev_attr_wmt_stp_query.attr,
	&dev_attr_wmt_stp_full.attr,
	&dev_attr_wmt_patch.attr,
	&dev_attr_wlan_boot.attr,
	NULL,
};
ATTRIBUTE_GROUPS(sl1_btif);

static int sl1_btif_probe(struct platform_device *pdev)
{
	struct device *dev = &pdev->dev;
	struct sl1_btif *btif;
	struct device_node *emi_node;
	struct reserved_mem *emi;

	btif = devm_kzalloc(dev, sizeof(*btif), GFP_KERNEL);
	if (!btif)
		return -ENOMEM;

	btif->dev = dev;
	btif->base = devm_platform_ioremap_resource(pdev, 0);
	if (IS_ERR(btif->base))
		return PTR_ERR(btif->base);

	btif->infracfg = syscon_regmap_lookup_by_phandle(dev->of_node, "mediatek,infracfg");
	if (IS_ERR(btif->infracfg))
		return dev_err_probe(dev, PTR_ERR(btif->infracfg), "cannot access CONN EMI remap\n");
	emi_node = of_parse_phandle(dev->of_node, "memory-region", 0);
	if (!emi_node)
		return dev_err_probe(dev, -EINVAL, "missing CONN EMI reservation\n");
	emi = of_reserved_mem_lookup(emi_node);
	of_node_put(emi_node);
	if (!emi || !IS_ALIGNED(emi->base, SZ_1M) || emi->size < SZ_1M ||
	    (emi->base >> 20) > CONN_EMI_ADDR_MASK)
		return dev_err_probe(dev, -EINVAL, "invalid CONN EMI reservation\n");
	btif->emi_base = emi->base;

	btif->clock = devm_clk_get(dev, "btif");
	if (IS_ERR(btif->clock))
		return dev_err_probe(dev, PTR_ERR(btif->clock), "cannot get BTIF clock\n");

	mutex_init(&btif->lock);
	platform_set_drvdata(pdev, btif);
#ifdef SL1_ENABLE_HCI
	return sl1_hci_register(btif);
#else
	return 0;
#endif
}

static const struct of_device_id sl1_btif_match[] = {
	{ .compatible = "cmcc,sl1-btif-probe" },
	{ }
};

static struct platform_driver sl1_btif_driver = {
	.probe = sl1_btif_probe,
	.driver = {
		.name = "sl1-btif-probe",
		.of_match_table = sl1_btif_match,
		.dev_groups = sl1_btif_groups,
	},
};
module_platform_driver(sl1_btif_driver);
MODULE_LICENSE("GPL");
