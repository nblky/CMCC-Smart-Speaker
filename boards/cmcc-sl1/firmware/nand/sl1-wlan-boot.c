// SPDX-License-Identifier: GPL-2.0-only
/* MT8167 Gen2 AHB firmware boot via PIO for the SL1 RAM diagnostic. */
#include <linux/crc32.h>
#include <linux/device.h>
#include <linux/etherdevice.h>
#include <linux/firmware.h>
#include <linux/io.h>
#include <linux/iopoll.h>
#include <linux/of_address.h>
#include <linux/slab.h>
#include <linux/unaligned.h>
#include "sl1-wlan-boot.h"

#define WCIR			0x00
#define WCIR_READY		BIT(21)
#define WHLPCR			0x04
#define DRIVER_OWN		BIT(8)
#define REQUEST_DRIVER_OWN	BIT(9)
#define DISABLE_INTERRUPTS	BIT(1)
#define WTSR0			0x20
#define WTSR1			0x24
#define WTDR0			0x28
#define WTDR1			0x2c
#define WRDR0			0x30
#define WRDR1			0x34
#define WRPLR			0x50
#define HSTCR			0x58
#define BURST_4DW		BIT(24)
#define TARGET_RX0		(2U << 20)
#define TARGET_TX1		BIT(20)
#define TARGET_RX1		(3U << 20)

#define FW_HEADER		16U
#define SECTION_ENTRY		16U
#define CHUNK_SIZE		2048U
#define DOWNLOAD_HEADER		24U
#define TC0_BUFFERS		8U

struct sl1_wlan {
	struct device *dev;
	void __iomem *base;
	u8 *tx;
	u8 seq;
	unsigned int credits;
};

static u32 wlan_crc(const u8 *data, size_t len)
{
	return crc32_le(~0U, data, len) ^ ~0U;
}

static int validate_firmware(const struct firmware *fw)
{
	size_t end;
	u32 entries;

	if (fw->size < FW_HEADER || memcmp(fw->data, "MTKW", 4) ||
	    get_unaligned_le32(fw->data + 4) != wlan_crc(fw->data + 8, fw->size - 8))
		return -EBADMSG;
	entries = get_unaligned_le32(fw->data + 8);
	if (!entries || entries > (fw->size - FW_HEADER) / SECTION_ENTRY)
		return -EINVAL;
	end = FW_HEADER + (size_t)entries * SECTION_ENTRY;
	for (u32 i = 0; i < entries; i++) {
		const u8 *entry = fw->data + FW_HEADER + i * SECTION_ENTRY;
		u32 offset = get_unaligned_le32(entry);
		u32 len = get_unaligned_le32(entry + 8);
		u32 address = get_unaligned_le32(entry + 12);

		if (offset != end || !len || len > fw->size - end || len - 1 > U32_MAX - address)
			return -EINVAL;
		end += len;
	}
	return end == fw->size ? 0 : -EINVAL;
}

static void write_data_port(struct sl1_wlan *wlan, u32 target, u32 port, size_t len)
{
	writel(BURST_4DW | target | ALIGN(len, 4), wlan->base + HSTCR);
	for (size_t i = 0; i < ALIGN(len, 4); i += sizeof(u32))
		writel(get_unaligned_le32(wlan->tx + i), wlan->base + port);
}

static int send_command(struct sl1_wlan *wlan, u8 cmd, size_t len)
{
	u32 released;
	int ret;

	if (!wlan->credits) {
		ret = readl_poll_timeout(wlan->base + WTSR0, released, released & 0xff,
					 100, 1000000);
		if (ret)
			return ret;
		wlan->credits = min_t(u32, released & 0xff, TC0_BUFFERS);
	}
	wlan->credits--;
	put_unaligned_le16(ALIGN(len, 4), wlan->tx);
	wlan->tx[4] = cmd;
	wlan->tx[5] = ++wlan->seq;
	memset(wlan->tx + len, 0, ALIGN(len, 4) - len);
	write_data_port(wlan, 0, WTDR0, len);
	return 0;
}

static int check_download_event(struct sl1_wlan *wlan)
{
	u32 length, header, result;
	int ret;

	ret = readl_poll_timeout(wlan->base + WRPLR, length, length & 0xffff, 50, 2000000);
	if (ret)
		return ret;
	if ((length & 0xffff) != 8) {
		dev_err(wlan->dev, "WLAN unexpected RX length %#x\n", length);
		return -EPROTO;
	}
	writel(BURST_4DW | TARGET_RX0 | 8, wlan->base + HSTCR);
	header = readl(wlan->base + WRDR0);
	result = readl(wlan->base + WRDR0);
	if (header != ((u32)wlan->seq << 24 | BIT(16) | 8) || (result & 0xff)) {
		dev_err(wlan->dev, "WLAN download event %#x status %#x expected seq %u\n",
			header, result, wlan->seq);
		return -EREMOTEIO;
	}
	return 0;
}

static int download_firmware(struct sl1_wlan *wlan, const struct firmware *fw)
{
	u32 entries = get_unaligned_le32(fw->data + 8);
	u32 first_address = get_unaligned_le32(fw->data + FW_HEADER + 12);
	u32 chip;
	int ret;

	for (u32 i = 0; i < entries; i++) {
		const u8 *entry = fw->data + FW_HEADER + i * SECTION_ENTRY;
		const u8 *data = fw->data + get_unaligned_le32(entry);
		u32 length = get_unaligned_le32(entry + 8);
		u32 address = get_unaligned_le32(entry + 12);
		size_t pos = 0;

		while (pos < length) {
			size_t n = min_t(size_t, length - pos, CHUNK_SIZE);

			put_unaligned_le32(address + pos, wlan->tx + 8);
			put_unaligned_le32(n, wlan->tx + 12);
			put_unaligned_le32(wlan_crc(data + pos, n), wlan->tx + 16);
			/* The Gen2 ROM decrypts the block and acknowledges each command. */
			put_unaligned_le32(BIT(31) | BIT(0), wlan->tx + 20);
			memcpy(wlan->tx + DOWNLOAD_HEADER, data + pos, n);
			ret = send_command(wlan, 1, DOWNLOAD_HEADER + n);
			if (!ret)
				ret = check_download_event(wlan);
			if (ret) {
				dev_err(wlan->dev, "WLAN section %u offset %zu failed: %d\n",
					i + 1, pos, ret);
				return ret;
			}
			pos += n;
		}
		dev_info(wlan->dev, "WLAN section %u/%u acknowledged (%u bytes)\n",
			 i + 1, entries, length);
	}
	put_unaligned_le32(1, wlan->tx + 8);
	put_unaligned_le32(first_address, wlan->tx + 12);
	ret = send_command(wlan, 2, 16);
	if (ret)
		return ret;
	ret = readl_poll_timeout(wlan->base + WCIR, chip,
				 (chip & WCIR_READY) && (chip & 0xffff) == 0x8167,
				 10000, 5000000);
	dev_info(wlan->dev, "WLAN after firmware start WCIR=%#010x ready=%u\n",
		 chip, !!(chip & WCIR_READY));
	return ret;
}

static int runtime_command(struct sl1_wlan *wlan, u8 id, bool set, const u8 *data, size_t len)
{
	u32 released;
	int ret;

	if (!wlan->credits) {
		ret = readl_poll_timeout(wlan->base + WTSR1, released, released & 0xff, 100, 1000000);
		if (ret)
			return ret;
		wlan->credits = min_t(u32, released & 0xff, 4);
	}
	wlan->credits--;
	memset(wlan->tx, 0, ALIGN(8 + len, 4));
	put_unaligned_le16(ALIGN(8 + len, 4), wlan->tx);
	wlan->tx[3] = BIT(6) | (4 << 2); /* command packet, traffic class 4 */
	wlan->tx[4] = id;
	wlan->tx[5] = set;
	wlan->tx[6] = ++wlan->seq;
	if (data)
		memcpy(wlan->tx + 8, data, len);
	write_data_port(wlan, TARGET_TX1, WTDR1, 8 + len);
	return 0;
}

static int query_address(struct sl1_wlan *wlan, u8 *mac)
{
	u32 word;
	int ret = runtime_command(wlan, 0xc1, false, NULL, 12);

	if (ret)
		return ret;
	/* Unsolicited events can precede the answer on RX1. */
	for (int i = 0; i < 32; i++) {
		u8 event[20];
		unsigned int len;

		ret = readl_poll_timeout(wlan->base + WRPLR, word, word >> 16, 100, 1500000);
		if (ret)
			return ret;
		len = word >> 16;
		if (len < 8 || len > 4096)
			return -EPROTO;
		writel(BURST_4DW | TARGET_RX1 | ALIGN(len, 4), wlan->base + HSTCR);
		for (unsigned int j = 0; j < len; j += 4) {
			word = readl(wlan->base + WRDR1);
			if (j < sizeof(event))
				put_unaligned_le32(word, event + j);
		}
		if ((get_unaligned_le16(event + 2) & 3) != 1 ||
		    event[4] != 9 || event[5] != wlan->seq)
			continue;
		if (len < sizeof(event) || get_unaligned_le16(event) != len)
			return -EPROTO;
		ether_addr_copy(mac, event + 8);
		return 0;
	}
	return -ETIMEDOUT;
}

static int apply_factory_config(struct sl1_wlan *wlan)
{
	const struct firmware *record;
	const u8 *phy;
	u8 config[12] = {}, observed[ETH_ALEN];
	u8 sum = 0;
	int ret = request_firmware_direct(&record, "sl1/WIFI", wlan->dev);

	if (ret)
		return ret;
	if (record->size != 514 || !is_valid_ether_addr(record->data + 4)) {
		ret = -EBADMSG;
		goto out;
	}
	/* This diagnostic consumes the SL1's v0x0104 Gen2 manufacturing layout. */
	if (get_unaligned_le16(record->data) != 0x104) {
		ret = -EOPNOTSUPP;
		goto out;
	}
	for (size_t i = 0; i < 512; i++)
		sum = (i & 1) ? sum ^ record->data[i] : sum + record->data[i];
	if (record->data[512] != 0xaa || record->data[513] != sum) {
		ret = -EBADMSG;
		goto out;
	}
	/* The factory image uses the native Gen2 PHY layout on this board. */
	phy = record->data + 52;
	if ((get_unaligned_le32(phy + 72) & BIT(27)) && !get_unaligned_le32(phy + 28)) {
		ret = -EOPNOTSUPP;
		goto out;
	}
	readl(wlan->base + WTSR0);
	readl(wlan->base + WTSR1);
	wlan->credits = 4;
	if (record->data[196]) {
		ret = runtime_command(wlan, 0x28, true, record->data + 12, 40);
		if (ret)
			goto out;
	}
	ret = runtime_command(wlan, 0x31, true, phy, 144);
	if (ret)
		goto out;
	ether_addr_copy(config, record->data + 4);
	ret = runtime_command(wlan, 0xc1, true, config, sizeof(config));
	if (!ret)
		ret = query_address(wlan, observed);
	if (!ret && !ether_addr_equal(observed, config))
		ret = -ENXIO;
	if (!ret)
		dev_info(wlan->dev, "WLAN firmware MAC matches NVRAM; PHY submitted, TX power valid=%u\n",
			 record->data[196]);
out:
	if (ret)
		dev_err(wlan->dev, "WLAN factory configuration failed: %d\n", ret);
	release_firmware(record);
	return ret;
}

static int boot_firmware(struct sl1_wlan *wlan, const struct firmware *fw)
{
	u32 chip = readl(wlan->base + WCIR);
	u32 own;
	int ret;

	dev_info(wlan->dev, "WLAN AHB WCIR=%#010x\n", chip);
	if ((chip & 0xffff) != 0x8167)
		return -ENODEV;
	if (chip & WCIR_READY)
		return -EALREADY;
	/* The BSP repeats this request every 200 ms for up to two seconds. */
	for (int i = 0; i < 10; i++) {
		writel(REQUEST_DRIVER_OWN, wlan->base + WHLPCR);
		ret = readl_poll_timeout(wlan->base + WHLPCR, own, own & DRIVER_OWN, 1000, 200000);
		if (!ret)
			break;
	}
	dev_info(wlan->dev, "WLAN WHLPCR=%#010x driver_own=%u\n", own, !!(own & DRIVER_OWN));
	if (ret)
		return ret;
	writel(DISABLE_INTERRUPTS, wlan->base + WHLPCR);
	ret = download_firmware(wlan, fw);
	return ret ?: apply_factory_config(wlan);
}

int sl1_wlan_boot(struct device *dev)
{
	struct sl1_wlan wlan = { .dev = dev, .credits = TC0_BUFFERS };
	const struct firmware *fw;
	struct device_node *node;
	struct resource res;
	int ret;

	node = of_parse_phandle(dev->of_node, "cmcc,wlan-hif", 0);
	if (!node)
		return -ENODEV;
	ret = of_address_to_resource(node, 0, &res);
	of_node_put(node);
	if (ret)
		return ret;
	if (resource_size(&res) < HSTCR + sizeof(u32))
		return -EINVAL;
	ret = request_firmware(&fw, "WIFI_RAM_CODE_8167", dev);
	if (ret)
		return ret;
	ret = validate_firmware(fw);
	if (ret)
		goto done;
	wlan.base = devm_ioremap_resource(dev, &res);
	if (IS_ERR(wlan.base)) {
		ret = PTR_ERR(wlan.base);
		goto done;
	}
	wlan.tx = kzalloc(DOWNLOAD_HEADER + CHUNK_SIZE, GFP_KERNEL);
	if (!wlan.tx) {
		ret = -ENOMEM;
		goto done;
	}
	ret = boot_firmware(&wlan, fw);
	kfree(wlan.tx);
done:
	release_firmware(fw);
	return ret;
}
