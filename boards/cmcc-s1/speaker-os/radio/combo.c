// SPDX-License-Identifier: GPL-2.0-only
/* S1 has a single non-removable SDIO slot. Its Bluetooth half has no
 * independent discovery bus. Activate UART A once, before any HCI traffic. */
#include <linux/gpio/consumer.h>
#include <linux/mmc/card.h>
#include <linux/mmc/host.h>
#include <linux/mmc/sdio_func.h>
#include <linux/mmc/sdio_ids.h>
#include <linux/of.h>
#include <linux/of_platform.h>
#include <linux/platform_device.h>
#include "combo.h"

void cmcc_s1_combo_add(struct sdio_func *func);

void cmcc_s1_combo_add(struct sdio_func *func)
{
	static struct property enable = {
		.name = "status", .length = sizeof("okay"), .value = "okay",
	};
	static struct property disable = {
		.name = "status", .length = sizeof("disabled"), .value = "disabled",
	};
	static struct property clocks = { .name = "clocks" };
	static bool selected;
	struct device *host = mmc_dev(func->card->host);
	struct device_node *uart, *bt, *bus;
	struct platform_device *parent;
	struct gpio_desc *pin;
	enum s1_combo chip;
	int ret = -EINVAL;

	if (func->num != 1 || selected || !host->of_node)
		return;
	uart = of_parse_phandle(host->of_node, "cmcc,combo-uart", 0);
	if (!uart)
		return;
	chip = s1_combo_id(func, func->card->sdio_func[1]);
	bt = of_get_child_by_name(uart, "bluetooth");
	if (chip == S1_UNKNOWN || of_device_is_available(uart) || !bt ||
	    !of_device_is_compatible(bt, "realtek,rtl8723ds-bt"))
		goto out;

	/* Property objects belong to the live tree after of_update_property.
	 * Never relink one on SDIO power cycles or driver reprobes. */
	selected = true;
	if (chip == S1_AIC8800D80 || chip == S1_AIC8800D40N) {
		clocks.value = (void *)of_get_property(uart, "cmcc,aic-clocks",
						       &clocks.length);
		if (!clocks.value || of_update_property(uart, &clocks) ||
		    of_update_property(bt, &disable))
			goto out;
		/* Hold BT_REG_ON for the lifetime of the soldered controller,
		 * including across an AIC SDIO driver rebind. */
		pin = devm_fwnode_gpiod_get_index(host, of_fwnode_handle(bt),
						 "enable", 0, GPIOD_OUT_HIGH, "s1-aic-bt");
		if (IS_ERR(pin)) {
			ret = PTR_ERR(pin);
			goto out;
		}
	}
	bus = of_get_parent(uart);
	parent = of_find_device_by_node(bus);
	of_node_put(bus);
	if (!parent)
		goto out;
	ret = of_update_property(uart, &enable);
	if (!ret && !of_platform_device_create(uart, NULL, &parent->dev))
		ret = -ENODEV;
	put_device(&parent->dev);
out:
	if (ret)
		dev_warn(host, "S1 SDIO %04x:%04x: UART not activated (%d)\n",
			 func->vendor, func->device, ret);
	else
		dev_info(host, "S1 SDIO %04x:%04x: %s\n", func->vendor, func->device,
			 chip == S1_RTL8723DS ? "RTL8723DS H5" :
			 chip == S1_AIC8800D80 ? "AIC8800D80 H4" : "AIC8800D40N family H4");
	of_node_put(bt);
	of_node_put(uart);
}
