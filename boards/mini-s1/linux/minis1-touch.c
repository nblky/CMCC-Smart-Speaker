// SPDX-License-Identifier: GPL-2.0-only
#include <linux/delay.h>
#include <linux/gpio/consumer.h>
#include <linux/i2c.h>
#include <linux/input.h>
#include <linux/interrupt.h>
#include <linux/module.h>
#include <linux/regmap.h>

#define AW9163_ID		0x00
#define AW9163_KEY_STATE	0x31
#define AW9163_KEY_IRQ		0x32
#define AW9163_CHIP_ID		0xb223
#define AW9163_SOFT_RESET	0x55aa

/* miniS1-box-v2 electrode order, with standard codes for the tested keys. */
static const unsigned short minis1_keys[] = {
	KEY_MICMUTE, KEY_VOLUMEDOWN, KEY_VOLUMEUP, KEY_PLAYPAUSE, KEY_PHONE,
};

/* Factory electrode enables, thresholds, calibration and debounce. */
static const struct reg_sequence minis1_touch_config[] = {
	{ 0x01, 0x0000 },
	{ 0x50, 0x001c }, { 0x51, 0x0000 }, { 0x57, 0x3300 },
	{ 0x58, 0x0003 }, { 0x59, 0x0000 }, { 0x5a, 0x0000 },
	{ 0x5b, 0x0000 }, { 0x52, 0x00a1 }, { 0x18, 0x1800 },
	{ 0x02, 0x0000 }, { 0x11, 0x0084 }, { 0x12, 0x0282 },
	{ 0x13, 0x1111 }, { 0x14, 0x1111 }, { 0x15, 0x1111 },
	{ 0x0a, 0x4045 }, { 0x0b, 0x4045 }, { 0x0c, 0x4045 },
	{ 0x0d, 0x4045 }, { 0x0e, 0x4045 }, { 0x0f, 0x4045 },
	{ 0x1b, 0x0202 }, { 0x1c, 0x0402 }, { 0x07, 0x001f },
	{ 0x03, 0x001f }, { 0x19, 0x0005 }, { 0x21, 0x0000 },
	{ 0x20, 0x0000 }, { 0x27, 0x0000 }, { 0x2c, 0x0000 },
	{ 0x22, 0x0000 }, { 0x2d, 0x0000 },
	{ 0x01, 0x0003 },
};

static const struct regmap_config minis1_touch_regmap = {
	.reg_bits = 8,
	.val_bits = 16,
	.val_format_endian = REGMAP_ENDIAN_BIG,
	.max_register = 0x61,
};

struct minis1_touch {
	struct regmap *regs;
	struct input_dev *input;
};

static irqreturn_t minis1_touch_irq(int irq, void *data)
{
	struct minis1_touch *touch = data;
	unsigned int pending, state, i;
	int ret;

	ret = regmap_read(touch->regs, AW9163_KEY_IRQ, &pending);
	if (!ret)
		ret = regmap_read(touch->regs, AW9163_KEY_STATE, &state);
	if (ret) {
		dev_warn_ratelimited(&touch->input->dev,
				     "Could not read touch state: %d\n", ret);
		return IRQ_HANDLED;
	}

	/* Report the full snapshot so the next IRQ can recover a missed release. */
	for (i = 0; i < ARRAY_SIZE(minis1_keys); i++)
		input_report_key(touch->input, minis1_keys[i], !!(state & BIT(i)));
	input_sync(touch->input);

	return IRQ_HANDLED;
}

static int minis1_touch_probe(struct i2c_client *client)
{
	struct device *dev = &client->dev;
	struct minis1_touch *touch;
	struct gpio_desc *reset;
	unsigned int id, i;
	int ret;

	touch = devm_kzalloc(dev, sizeof(*touch), GFP_KERNEL);
	if (!touch)
		return -ENOMEM;

	touch->regs = devm_regmap_init_i2c(client, &minis1_touch_regmap);
	if (IS_ERR(touch->regs))
		return PTR_ERR(touch->regs);

	reset = devm_gpiod_get(dev, "reset", GPIOD_OUT_HIGH);
	if (IS_ERR(reset))
		return dev_err_probe(dev, PTR_ERR(reset), "Could not get reset GPIO\n");

	usleep_range(2000, 3000);
	gpiod_set_value_cansleep(reset, 0);
	usleep_range(5000, 6000);

	ret = regmap_read(touch->regs, AW9163_ID, &id);
	if (ret)
		return dev_err_probe(dev, ret, "Could not read chip ID\n");
	if (id != AW9163_CHIP_ID)
		return dev_err_probe(dev, -ENODEV, "Unexpected chip ID %#x\n", id);

	ret = regmap_write(touch->regs, AW9163_ID, AW9163_SOFT_RESET);
	if (ret)
		return ret;
	usleep_range(2000, 3000);
	ret = regmap_multi_reg_write(touch->regs, minis1_touch_config,
				     ARRAY_SIZE(minis1_touch_config));
	if (ret)
		return dev_err_probe(dev, ret, "Could not configure touch electrodes\n");

	touch->input = devm_input_allocate_device(dev);
	if (!touch->input)
		return -ENOMEM;
	touch->input->name = "CMCC-MINI S1I touch keys";
	touch->input->id.bustype = BUS_I2C;
	for (i = 0; i < ARRAY_SIZE(minis1_keys); i++)
		input_set_capability(touch->input, EV_KEY, minis1_keys[i]);

	ret = input_register_device(touch->input);
	if (ret)
		return ret;

	ret = devm_request_threaded_irq(dev, client->irq, NULL, minis1_touch_irq,
					IRQF_ONESHOT, dev_name(dev), touch);
	if (ret)
		return dev_err_probe(dev, ret, "Could not request touch IRQ\n");

	disable_irq(client->irq);
	minis1_touch_irq(client->irq, touch);
	enable_irq(client->irq);
	return 0;
}

static const struct of_device_id minis1_touch_of_match[] = {
	{ .compatible = "baidu,minis1-aw9163" },
	{ }
};
MODULE_DEVICE_TABLE(of, minis1_touch_of_match);

static struct i2c_driver minis1_touch_driver = {
	.driver = {
		.name = "minis1-touch",
		.of_match_table = minis1_touch_of_match,
	},
	.probe = minis1_touch_probe,
};
module_i2c_driver(minis1_touch_driver);

MODULE_DESCRIPTION("CMCC-MINI S1I AW9163 capacitive keys");
MODULE_LICENSE("GPL");
