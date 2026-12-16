// SPDX-License-Identifier: GPL-2.0-only
/* X1830 internal codec, using the power sequence in the X1830 manual. */
#include <linux/clk.h>
#include <linux/delay.h>
#include <linux/gpio/consumer.h>
#include <linux/module.h>
#include <linux/of.h>
#include <linux/platform_device.h>
#include <linux/regmap.h>
#include <sound/soc.h>
#include <sound/tlv.h>

#define CODEC_GLOBAL       0x000
#define CODEC_ADC_FORMAT   0x008
#define CODEC_MODE         0x00c
#define CODEC_DAC_FORMAT   0x010
#define CODEC_DAC_SLOT     0x014
#define CODEC_GAIN_CONTROL 0x028
#define CODEC_ANALOG_ADC   0x084
#define CODEC_MIC_CONTROL  0x088
#define CODEC_ALC          0x08c
#define CODEC_ADC_POWER    0x090
#define CODEC_ANALOG_DAC   0x094
#define CODEC_HP_CONTROL   0x098
#define CODEC_HP_GAIN      0x09c
#define CODEC_CHARGE       0x0a0
#define CODEC_SAMPLE_RATE  0x110

struct x1830_codec {
	struct regmap *registers;
	struct gpio_desc *speaker_enable;
};

static const struct reg_sequence x1830_power_up[] = {
	{ CODEC_GLOBAL, 0, 10000 },
	{ CODEC_GLOBAL, 3, 10000 },
	/* The internal codec supplies I2S clocks with two 32-bit slots. */
	{ CODEC_MODE, 0x3e },
	{ CODEC_ADC_FORMAT, 0x93 }, /* Mono, left/right swap as wired on CMCC-MINI S1I. */
	{ CODEC_DAC_FORMAT, 0x10 },
	{ CODEC_DAC_SLOT, 0x0e },
	{ CODEC_SAMPLE_RATE, 1 }, /* 48 kHz */
	{ CODEC_HP_GAIN, 0x40 | 16, 10000 },
	{ CODEC_CHARGE, 0x81, 10000 },
	{ CODEC_CHARGE, 0x83, 30000 },
	{ CODEC_CHARGE, 0x87, 30000 },
	{ CODEC_CHARGE, 0x8f, 30000 },
	{ CODEC_CHARGE, 0x9f, 30000 },
	{ CODEC_CHARGE, 0xbf, 30000 },
	{ CODEC_CHARGE, 0xff, 30000 },
	{ CODEC_CHARGE, 0x81, 20000 },
};

static const struct reg_sequence x1830_dac_enable[] = {
	{ CODEC_ANALOG_DAC, BIT(6), 10000 },
	{ CODEC_ANALOG_DAC, 0x60, 10000 },
	{ CODEC_ANALOG_DAC, 0x68, 10000 },
	{ CODEC_ANALOG_DAC, 0x6c, 10000 },
	{ CODEC_ANALOG_DAC, 0x6e, 10000 },
	{ CODEC_ANALOG_DAC, 0x6f, 10000 },
	{ CODEC_HP_CONTROL, 0x80, 10000 },
	{ CODEC_HP_CONTROL, 0xc0, 10000 },
	{ CODEC_HP_CONTROL, 0xe0, 10000 },
};

static const struct reg_sequence x1830_dac_disable[] = {
	{ CODEC_HP_CONTROL, 0xc0, 10000 },
	{ CODEC_HP_CONTROL, 0x80, 10000 },
	{ CODEC_HP_CONTROL, 0, 10000 },
	{ CODEC_ANALOG_DAC, 0x6d, 10000 },
	{ CODEC_ANALOG_DAC, 0x69, 10000 },
	{ CODEC_ANALOG_DAC, 0x61, 10000 },
	{ CODEC_ANALOG_DAC, 0, 10000 },
};

/* The factory playback path also powers this analog block. */
static const struct reg_sequence x1830_analog_enable[] = {
	{ CODEC_ALC, 0x1f },
	{ CODEC_ANALOG_ADC, 0x80, 10000 },
	{ CODEC_ADC_POWER, 0x80, 10000 },
	{ CODEC_ANALOG_ADC, 0x90, 10000 },
	{ CODEC_MIC_CONTROL, 0x01, 10000 },
	{ CODEC_ADC_POWER, 0xc0, 10000 },
	{ CODEC_ANALOG_ADC, 0x98, 10000 },
	{ CODEC_ADC_POWER, 0xe0, 10000 },
	{ CODEC_ADC_POWER, 0xf0, 10000 },
	{ CODEC_MIC_CONTROL, 0x53, 10000 },
	{ CODEC_ANALOG_ADC, 0xb8, 10000 },
	{ CODEC_ALC, 0x0c, 10000 },
	{ CODEC_MIC_CONTROL, 0x5b, 10000 },
	{ CODEC_GAIN_CONTROL, 0x08, 10000 },
};

static const struct reg_sequence x1830_analog_disable[] = {
	{ CODEC_MIC_CONTROL, 0, 10000 },
	{ CODEC_ADC_POWER, 0, 10000 },
	{ CODEC_ANALOG_ADC, 0 },
};

static int x1830_analog_event(struct snd_soc_dapm_widget *widget,
			      struct snd_kcontrol *control, int event)
{
	struct snd_soc_component *component = snd_soc_dapm_to_component(widget->dapm);
	struct x1830_codec *codec = snd_soc_component_get_drvdata(component);

	if (event == SND_SOC_DAPM_PRE_PMU)
		return regmap_multi_reg_write(codec->registers, x1830_analog_enable,
					      ARRAY_SIZE(x1830_analog_enable));
	return regmap_multi_reg_write(codec->registers, x1830_analog_disable,
				      ARRAY_SIZE(x1830_analog_disable));
}

static int x1830_dac_event(struct snd_soc_dapm_widget *widget,
			   struct snd_kcontrol *control, int event)
{
	struct snd_soc_component *component = snd_soc_dapm_to_component(widget->dapm);
	struct x1830_codec *codec = snd_soc_component_get_drvdata(component);
	struct regmap *map = codec->registers;
	int ret;

	if (event == SND_SOC_DAPM_PRE_PMU) {
		ret = regmap_update_bits(map, CODEC_HP_GAIN, GENMASK(7, 6), BIT(7));
		if (ret)
			return ret;
		ret = regmap_multi_reg_write(map, x1830_dac_enable,
					     ARRAY_SIZE(x1830_dac_enable));
		if (ret)
			return ret;
		gpiod_set_value_cansleep(codec->speaker_enable, 1);
		return 0;
	}

	gpiod_set_value_cansleep(codec->speaker_enable, 0);
	ret = regmap_multi_reg_write(map, x1830_dac_disable,
				     ARRAY_SIZE(x1830_dac_disable));
	if (ret)
		return ret;
	return regmap_update_bits(map, CODEC_HP_GAIN, GENMASK(7, 6), BIT(6));
}

static const DECLARE_TLV_DB_SCALE(x1830_hp_gain, -3900, 150, 0);

static const struct snd_kcontrol_new x1830_controls[] = {
	SOC_SINGLE_TLV("Master Playback Volume", CODEC_HP_GAIN, 0, 26, 0,
		       x1830_hp_gain),
};

static const struct snd_soc_dapm_widget x1830_widgets[] = {
	SND_SOC_DAPM_SUPPLY("Analog Power", SND_SOC_NOPM, 0, 0, x1830_analog_event,
			    SND_SOC_DAPM_PRE_PMU | SND_SOC_DAPM_POST_PMD),
	SND_SOC_DAPM_DAC_E("DAC", "Playback", SND_SOC_NOPM, 0, 0,
			   x1830_dac_event, SND_SOC_DAPM_PRE_PMU | SND_SOC_DAPM_POST_PMD),
	SND_SOC_DAPM_OUTPUT("HPOUT"),
	SND_SOC_DAPM_INPUT("MIC"),
	SND_SOC_DAPM_ADC("ADC", "Capture", SND_SOC_NOPM, 0, 0),
};

static const struct snd_soc_dapm_route x1830_routes[] = {
	{ "DAC", NULL, "Analog Power" },
	{ "ADC", NULL, "Analog Power" },
	{ "HPOUT", NULL, "DAC" },
	{ "ADC", NULL, "MIC" },
};

static const struct snd_soc_component_driver x1830_component = {
	.controls = x1830_controls,
	.num_controls = ARRAY_SIZE(x1830_controls),
	.dapm_widgets = x1830_widgets,
	.num_dapm_widgets = ARRAY_SIZE(x1830_widgets),
	.dapm_routes = x1830_routes,
	.num_dapm_routes = ARRAY_SIZE(x1830_routes),
};

static struct snd_soc_dai_driver x1830_codec_dai = {
	.name = "x1830-codec",
	.playback = {
		.stream_name = "Playback",
		.channels_min = 2,
		.channels_max = 2,
		.rates = SNDRV_PCM_RATE_48000,
		.formats = SNDRV_PCM_FMTBIT_S16_LE,
	},
	.capture = {
		.stream_name = "Capture",
		.channels_min = 2,
		.channels_max = 2,
		.rates = SNDRV_PCM_RATE_48000,
		.formats = SNDRV_PCM_FMTBIT_S16_LE,
	},
};

static const struct regmap_config x1830_codec_regmap = {
	.reg_bits = 32,
	.val_bits = 32,
	.reg_stride = 4,
	.max_register = 0x130,
};

static int x1830_codec_probe(struct platform_device *pdev)
{
	struct device *dev = &pdev->dev;
	struct x1830_codec *codec;
	void __iomem *base;
	struct clk *clock;
	int ret;

	codec = devm_kzalloc(dev, sizeof(*codec), GFP_KERNEL);
	if (!codec)
		return -ENOMEM;
	codec->speaker_enable = devm_gpiod_get(dev, "speaker-enable", GPIOD_OUT_LOW);
	if (IS_ERR(codec->speaker_enable))
		return dev_err_probe(dev, PTR_ERR(codec->speaker_enable), "speaker enable GPIO\n");
	clock = devm_clk_get_enabled(dev, "aic");
	if (IS_ERR(clock))
		return dev_err_probe(dev, PTR_ERR(clock), "codec bus clock\n");
	base = devm_platform_ioremap_resource(pdev, 0);
	if (IS_ERR(base))
		return PTR_ERR(base);
	codec->registers = devm_regmap_init_mmio(dev, base, &x1830_codec_regmap);
	if (IS_ERR(codec->registers))
		return PTR_ERR(codec->registers);
	platform_set_drvdata(pdev, codec);

	ret = regmap_multi_reg_write(codec->registers, x1830_power_up, ARRAY_SIZE(x1830_power_up));
	if (ret)
		return ret;
	return devm_snd_soc_register_component(dev, &x1830_component, &x1830_codec_dai, 1);
}

static const struct of_device_id x1830_codec_of_match[] = {
	{ .compatible = "ingenic,x1830-codec" },
	{}
};
MODULE_DEVICE_TABLE(of, x1830_codec_of_match);

static struct platform_driver x1830_codec_driver = {
	.probe = x1830_codec_probe,
	.driver = {
		.name = "x1830-codec",
		.of_match_table = x1830_codec_of_match,
	},
};
module_platform_driver(x1830_codec_driver);
MODULE_LICENSE("GPL");
