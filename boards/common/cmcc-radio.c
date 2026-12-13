// SPDX-License-Identifier: GPL-2.0-only
/* One immutable identity per boot, shared by SDIO and the H5 UART. */
#include <linux/cmcc-radio.h>
#include <linux/device.h>
#include <linux/device/driver.h>
#include <linux/etherdevice.h>
#include <linux/hex.h>
#include <linux/mutex.h>

static DEFINE_MUTEX(radio_lock);
static struct cmcc_radio radio __aligned(2);
static bool loaded;

static bool usable(const u8 *addr)
{
	static const u8 placeholder[] = { 0x00, 0xe0, 0x4c, 0x23, 0x99, 0x87 };

	return is_valid_ether_addr(addr) && memcmp(addr, placeholder, ETH_ALEN);
}

bool cmcc_parse_mac(const u8 *data, size_t len, u8 *addr)
{
	u8 parsed[ETH_ALEN] __aligned(2);
	int i, stride;

	if (len != 12 && len != 17)
		return false;
	stride = len == 17 ? 3 : 2;
	for (i = 0; i < ETH_ALEN; i++) {
		if (i && stride == 3 && data[i * stride - 1] != ':')
			return false;
		if (hex2bin(parsed + i, (const char *)data + i * stride, 1))
			return false;
	}
	if (!usable(parsed))
		return false;
	memcpy(addr, parsed, ETH_ALEN);
	return true;
}

static void derive_bt(void)
{
	if (usable(radio.bt) || !usable(radio.wifi))
		return;
	memcpy(radio.bt, radio.wifi, ETH_ALEN);
	/* Preserve the fallback used by the previous firmware. */
	radio.bt[0] ^= is_local_ether_addr(radio.bt) ? 0x04 : 0x02;
	pr_info("cmcc-radio: Bluetooth derived from permanent WLAN address\n");
}

int cmcc_radio_prepare(struct device *dev, bool need_bt)
{
	int ret;

	guard(mutex)(&radio_lock);
	if (!loaded) {
		ret = cmcc_factory_read(&radio);
		if (ret == -EPROBE_DEFER &&
		    driver_deferred_probe_check_state(dev) == -EPROBE_DEFER)
			return -EPROBE_DEFER;
		if (ret)
			dev_warn(dev, "factory MAC unavailable (%d), using radio eFuse\n", ret);
		loaded = true;
		derive_bt();
	}
	/* Retry via the driver core after SDIO probes, before opening H5. */
	if (need_bt && !usable(radio.bt))
		return -EPROBE_DEFER;
	return 0;
}

void cmcc_wifi_address(u8 *efuse)
{
	guard(mutex)(&radio_lock);
	if (usable(radio.wifi)) {
		memcpy(efuse, radio.wifi, ETH_ALEN);
	} else if (usable(efuse)) {
		memcpy(radio.wifi, efuse, ETH_ALEN);
		pr_info("cmcc-radio: WLAN from RTL8723DS eFuse\n");
		derive_bt();
	} else {
		/* Let rtw88 handle the invalid WLAN address. Never bind Bluetooth
		 * to the random address it generates in this case. */
		memset(efuse, 0, ETH_ALEN);
	}
}

bool cmcc_bt_address(u8 *addr)
{
	guard(mutex)(&radio_lock);
	if (!usable(radio.bt))
		return false;
	memcpy(addr, radio.bt, ETH_ALEN);
	return true;
}
