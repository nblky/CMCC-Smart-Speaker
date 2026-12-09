// SPDX-License-Identifier: GPL-2.0-only
/*
 * CMCC SL1 microphone array. Register programming follows the ES7210
 * single-LRCK cascade sequence by David Yang, Everest Semiconductor (2018).
 * Both four-channel ADCs share an eight-slot frame, clocked by the MT8516.
 */
#include <linux/i2c.h>
#include <linux/module.h>
#include <linux/regmap.h>
#include <sound/soc.h>

static const struct regmap_config sl1_adc_regmap = {
	.reg_bits = 8, .val_bits = 8, .max_register = 0x4c,
	.use_single_read = true, .use_single_write = true,
};

/* DSP B aligns slot zero to the frame edge. The AFE supplies 256fs MCLK. */
static const struct reg_sequence sl1_adc_start[] = {
	{0x00, 0xff}, {0x00, 0x32}, {0x09, 0x30}, {0x0a, 0x30},
	{0x23, 0x2a}, {0x22, 0x0a}, {0x21, 0x2a}, {0x20, 0x0a},
	{0x11, 0x73}, {0x12, 0x01}, /* 16-bit, one LRCK, daisy chain */
	{0x40, 0xc3}, {0x41, 0x70}, {0x42, 0x70},
	{0x43, 0x1c}, {0x44, 0x1c}, {0x45, 0x1c}, {0x46, 0x1c},
	{0x47, 0x08}, {0x48, 0x08}, {0x49, 0x08}, {0x4a, 0x08},
	{0x07, 0x20}, {0x02, 0xc1}, {0x06, 0x04},
	{0x4b, 0x0f}, {0x4c, 0x0f}, {0x00, 0x71}, {0x00, 0x41},
};

static int sl1_adc_mute(struct snd_soc_dai *dai, int mute, int stream)
{
	struct regmap *map = dev_get_regmap(dai->dev, NULL);
	int ret = regmap_update_bits(map, 0x14, 3, mute ? 3 : 0);

	if (ret)
		return ret;
	return regmap_update_bits(map, 0x15, 3, mute ? 3 : 0);
}

static int sl1_adc_prepare(struct snd_pcm_substream *sub, struct snd_soc_dai *dai)
{
	struct regmap *map = dev_get_regmap(dai->dev, NULL);
	int ret = regmap_multi_reg_write(map, sl1_adc_start, ARRAY_SIZE(sl1_adc_start));

	if (ret)
		return ret;
	return regmap_update_bits(map, 0x08, BIT(3), BIT(3));
}

static const struct snd_soc_dai_ops sl1_adc_ops = {
	.prepare = sl1_adc_prepare,
	.mute_stream = sl1_adc_mute,
};

static struct snd_soc_dai_driver sl1_adc_dai = {
	.name = "sl1-es7210",
	.capture = {
		.stream_name = "ADC Capture",
		/* The bus carries eight interleaved slots across the two chips. */
		.channels_min = 8, .channels_max = 8,
		.rates = SNDRV_PCM_RATE_16000 | SNDRV_PCM_RATE_48000,
		.formats = SNDRV_PCM_FMTBIT_S16_LE,
	},
	.ops = &sl1_adc_ops,
};

static const struct snd_soc_component_driver sl1_adc_component = {
	.endianness = 1,
};

static int sl1_adc_probe(struct i2c_client *client)
{
	unsigned int id_hi, id_lo;
	struct regmap *map = devm_regmap_init_i2c(client, &sl1_adc_regmap);
	int ret;

	if (IS_ERR(map))
		return PTR_ERR(map);
	ret = regmap_read(map, 0x3d, &id_hi);
	if (!ret)
		ret = regmap_read(map, 0x3e, &id_lo);
	if (ret)
		return ret;
	if (id_hi != 0x72 || id_lo != 0x10)
		return dev_err_probe(&client->dev, -ENODEV, "unexpected ADC ID %02x%02x\n", id_hi, id_lo);
	return devm_snd_soc_register_component(&client->dev, &sl1_adc_component, &sl1_adc_dai, 1);
}

static const struct of_device_id sl1_adc_match[] = {
	{ .compatible = "cmcc,sl1-es7210" }, {}
};
MODULE_DEVICE_TABLE(of, sl1_adc_match);
static struct i2c_driver sl1_adc_driver = {
	.driver = { .name = "sl1-es7210", .of_match_table = sl1_adc_match },
	.probe = sl1_adc_probe,
};
module_i2c_driver(sl1_adc_driver);
MODULE_LICENSE("GPL");
