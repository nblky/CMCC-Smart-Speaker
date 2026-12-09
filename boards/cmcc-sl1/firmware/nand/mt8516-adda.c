// SPDX-License-Identifier: GPL-2.0-only
/*
 * MT8516 internal DAC and headphone drivers. Playback sequence derived from
 * MediaTek's MT8167 codec and AFE drivers (Copyright 2016 MediaTek Inc.).
 */
#include <linux/bitfield.h>
#include <linux/delay.h>
#include <linux/ktime.h>
#include <linux/mfd/syscon.h>
#include <linux/of.h>
#include <linux/regmap.h>
#include <sound/pcm_params.h>
#include <sound/soc.h>
#include <sound/tlv.h>
#include "../common/mtk-base-afe.h"
#include "mt8516-afe-clk.h"
#include "mt8516-afe-common.h"
#include "mt8516-reg.h"

#define DL_SRC_CTRL             0x108
#define DL_SRC_GAIN             0x10c
#define UL_DL_CTRL              0x124
#define DL_PREDIS0              0x260
#define DL_PREDIS1              0x264
#define ABB_ENABLE              0xf00
#define ABB_RATE                0xf04
#define ABB_DC_LEFT             0xf0c
#define ABB_DC_RIGHT            0xf10
#define ABB_DC_ENABLE           0xf28
#define ABB_LATCH               0xf2c

#define CODEC_VCM               0x700
#define CODEC_HP                0x704
#define CODEC_DEPOP             0x708
#define CODEC_CLOCK             0x70c
#define CODEC_DL_CLOCK          0x710
#define VCM14                   (BIT(19) | BIT(1))
#define HP_DACS                 (BIT(15) | BIT(14))
#define HP_DRIVERS              (BIT(12) | BIT(11))
#define HP_REFS                 (BIT(27) | BIT(17) | BIT(16))
#define DEPOP_MUX               BIT(25)
#define DEPOP_VCM_GEN           BIT(22)
#define HP_PRECHARGE_RELEASE    BIT(28)
#define HP_GAIN_L               GENMASK(2, 0)
#define HP_GAIN_R               GENMASK(5, 3)
#define HP_GAIN                 GENMASK(5, 0)
#define DEPOP_CHARGE_STEP       GENMASK(20, 19)
#define DEPOP_CHARGE            BIT(18)
#define HP_PRECHARGE_MS         350

/* The SL1 codec keeps its common-mode generator connected while idle. */
static int adda_precharge(struct mt8516_afe_private *priv, bool first)
{
	u32 mask = GENMASK(31, 30) | GENMASK(25, 18) | BIT(28) | BIT(27);
	u32 idle = DEPOP_MUX | DEPOP_VCM_GEN | GENMASK(24, 23) | DEPOP_CHARGE |
		   FIELD_PREP(DEPOP_CHARGE_STEP, priv->hp_charge_step);
	bool changed;
	int ret;

	ret = regmap_update_bits_check(priv->adda_analog, CODEC_DEPOP, mask, idle, &changed);
	if (!ret && (first || changed))
		priv->hp_charge_ready = ktime_add_ms(ktime_get(), HP_PRECHARGE_MS);
	return ret;
}

static int adda_dai_probe(struct snd_soc_dai *dai)
{
	struct mtk_base_afe *afe = snd_soc_dai_get_drvdata(dai);

	return adda_precharge(afe->platform_priv, true);
}

static int adda_dai_remove(struct snd_soc_dai *dai)
{
	struct mtk_base_afe *afe = snd_soc_dai_get_drvdata(dai);
	struct mt8516_afe_private *priv = afe->platform_priv;

	return regmap_clear_bits(priv->adda_analog, CODEC_DEPOP,
				 DEPOP_CHARGE | DEPOP_MUX | DEPOP_VCM_GEN);
}

/* Keep the requested stereo gain while the depop sequence owns the pins. */
static int adda_gain_get(struct snd_kcontrol *k, struct snd_ctl_elem_value *val)
{
	struct snd_soc_component *component = snd_kcontrol_chip(k);
	struct mtk_base_afe *afe = snd_soc_component_get_drvdata(component);
	struct mt8516_afe_private *priv = afe->platform_priv;

	snd_soc_dapm_mutex_lock(component->card);
	val->value.integer.value[0] = FIELD_GET(HP_GAIN_L, priv->hp_gain);
	val->value.integer.value[1] = FIELD_GET(HP_GAIN_R, priv->hp_gain);
	snd_soc_dapm_mutex_unlock(component->card);
	return 0;
}

static int adda_gain_put(struct snd_kcontrol *k, struct snd_ctl_elem_value *val)
{
	struct snd_soc_component *component = snd_kcontrol_chip(k);
	struct mtk_base_afe *afe = snd_soc_component_get_drvdata(component);
	struct mt8516_afe_private *priv = afe->platform_priv;
	long left = val->value.integer.value[0], right = val->value.integer.value[1];
	unsigned int gain;
	int ret = 0;

	if (left < 0 || left > 7 || right < 0 || right > 7)
		return -EINVAL;
	gain = FIELD_PREP(HP_GAIN_L, left) | FIELD_PREP(HP_GAIN_R, right);
	snd_soc_dapm_mutex_lock(component->card);
	if (gain != priv->hp_gain) {
		if (priv->adda_powered)
			ret = regmap_update_bits(priv->adda_analog, CODEC_HP, HP_GAIN, gain);
		if (!ret) {
			priv->hp_gain = gain;
			ret = 1;
		}
	}
	snd_soc_dapm_mutex_unlock(component->card);
	return ret;
}

static const DECLARE_TLV_DB_SCALE(adda_gain_db, -200, 200, 0);
static const struct snd_kcontrol_new adda_controls[] = {
	SOC_DOUBLE_EXT_TLV("Audio Amp Playback Volume", SND_SOC_NOPM, 0, 3, 7, 0,
			   adda_gain_get, adda_gain_put, adda_gain_db),
};

/* The ADDA and I2S rate fields have different encodings. */
static const struct {
	unsigned int rate;
	u8 i2s;
} adda_rates[] = {
	{ 8000, 0 }, { 11025, 1 }, { 12000, 2 }, { 16000, 4 },
	{ 22050, 5 }, { 24000, 6 }, { 32000, 8 }, { 44100, 9 }, { 48000, 10 },
};

static int adda_params(struct snd_pcm_substream *sub, struct snd_pcm_hw_params *params,
		       struct snd_soc_dai *dai)
{
	struct mtk_base_afe *afe = snd_soc_dai_get_drvdata(dai);
	struct mt8516_afe_private *priv = afe->platform_priv;

	for (unsigned int i = 0; i < ARRAY_SIZE(adda_rates); i++) {
		if (params_rate(params) == adda_rates[i].rate) {
			if (priv->adda_powered && priv->adda_rate != i)
				return -EBUSY;
			priv->adda_rate = i;
			return 0;
		}
	}
	return -EINVAL;
}

static void adda_analog_off(struct regmap *a)
{
	regmap_clear_bits(a, CODEC_HP, HP_GAIN);
	regmap_clear_bits(a, CODEC_DEPOP, HP_PRECHARGE_RELEASE);
	regmap_set_bits(a, CODEC_DEPOP, DEPOP_MUX);
	regmap_set_bits(a, CODEC_DEPOP, DEPOP_VCM_GEN);
	regmap_clear_bits(a, CODEC_HP, HP_DRIVERS);
	regmap_clear_bits(a, CODEC_HP, HP_DACS | BIT(13));
	regmap_clear_bits(a, CODEC_DEPOP, HP_REFS);
	regmap_clear_bits(a, CODEC_VCM, VCM14);
	regmap_clear_bits(a, CODEC_DL_CLOCK, BIT(15));
	regmap_clear_bits(a, CODEC_CLOCK, BIT(30));
	regmap_clear_bits(a, CODEC_HP, BIT(20));
}

static int adda_analog_on(struct mt8516_afe_private *priv)
{
	struct regmap *a = priv->adda_analog;
	int ret;

	regmap_update_bits(a, CODEC_HP, BIT(31) | GENMASK(10, 6) | HP_GAIN | BIT(20),
			   BIT(20)); /* lowest headphone gain, -2 dB */
	regmap_set_bits(a, CODEC_CLOCK, BIT(30));
	regmap_set_bits(a, CODEC_DL_CLOCK, BIT(15));
	regmap_set_bits(a, CODEC_VCM, VCM14);
	regmap_set_bits(a, CODEC_DEPOP, HP_REFS);
	regmap_set_bits(a, CODEC_HP, BIT(13) | HP_DACS);
	msleep(20);
	regmap_set_bits(a, CODEC_HP, HP_DRIVERS);
	/* The SL1 factory codec waits for both HP drivers before releasing VCM. */
	usleep_range(10000, 11000);
	ret = regmap_set_bits(a, CODEC_DEPOP, HP_PRECHARGE_RELEASE);
	if (ret)
		return ret;
	ret = regmap_clear_bits(a, CODEC_DEPOP, DEPOP_MUX);
	if (ret)
		return ret;
	ret = regmap_clear_bits(a, CODEC_DEPOP, DEPOP_VCM_GEN);
	if (ret)
		return ret;
	return regmap_update_bits(a, CODEC_HP, HP_GAIN, priv->hp_gain);
}

static int adda_dac_event(struct snd_soc_dapm_widget *w, struct snd_kcontrol *k,
			  int event)
{
	struct snd_soc_component *component = snd_soc_dapm_to_component(w->dapm);
	struct mtk_base_afe *afe = snd_soc_component_get_drvdata(component);
	struct mt8516_afe_private *priv = afe->platform_priv;
	struct regmap *map = afe->regmap;
	unsigned int code = priv->adda_rate;
	unsigned int rate = adda_rates[code].rate;
	unsigned int latch, src;
	s64 charge_left_us;
	int apll = rate % 11025 == 0 ? MT8516_AFE_APLL1 : MT8516_AFE_APLL2;
	int ret;

	if (event == SND_SOC_DAPM_POST_PMD) {
		if (!priv->adda_powered)
			return 0;
		ret = priv->adda_set_speaker ? priv->adda_set_speaker(component->card, false) : 0;
		goto power_down;
	}

	/* A restored or very recently probed codec may still be charging. */
	ret = adda_precharge(priv, false);
	if (ret)
		return ret;
	charge_left_us = ktime_us_delta(priv->hp_charge_ready, ktime_get());
	if (charge_left_us > 0)
		fsleep(charge_left_us);

	ret = mt8516_afe_enable_main_clk(afe);
	if (ret)
		return ret;
	ret = mt8516_afe_enable_apll(afe, apll);
	if (ret) {
		mt8516_afe_disable_main_clk(afe);
		return ret;
	}

	regmap_clear_bits(map, AUDIO_TOP_CON0, AUD_TCON0_PDN_DAC | AUD_TCON0_PDN_DAC_PREDIS);
	regmap_clear_bits(map, AFE_CONN_24BIT, AFE_CONN_24BIT_O03 | AFE_CONN_24BIT_O04);
	regmap_write(map, DL_PREDIS0, 0);
	regmap_write(map, DL_PREDIS1, 0);
	src = (code << 28) | GENMASK(25, 24) | GENMASK(12, 11) | BIT(1);
	if (rate == 8000 || rate == 16000)
		src |= BIT(5);
	regmap_write(map, DL_SRC_GAIN, 0xf74f0000);
	regmap_write(map, DL_SRC_CTRL, src | BIT(0));
	regmap_update_bits(map, AFE_I2S_CON1, AFE_I2S_CON1_RATE_MASK | AFE_I2S_CON1_LOW_JITTER_CLK |
			   AFE_I2S_CON1_FORMAT_I2S | AFE_I2S_CON1_WLEN_32BIT | AFE_I2S_CON1_EN,
			   FIELD_PREP(AFE_I2S_CON1_RATE_MASK, adda_rates[code].i2s) |
			   AFE_I2S_CON1_LOW_JITTER_CLK | AFE_I2S_CON1_FORMAT_I2S | AFE_I2S_CON1_EN);
	regmap_set_bits(map, UL_DL_CTRL, BIT(0));
	regmap_update_bits(map, ABB_RATE, GENMASK(3, 0), code);
	regmap_write(map, ABB_DC_LEFT, 0);
	regmap_write(map, ABB_DC_RIGHT, 0);
	regmap_set_bits(map, ABB_DC_ENABLE, BIT(0));
	regmap_read(map, ABB_LATCH, &latch);
	regmap_update_bits(map, ABB_LATCH, BIT(8) | BIT(9), (~latch & 3) << 8);
	regmap_set_bits(map, ABB_ENABLE, BIT(0));
	ret = adda_analog_on(priv);
	if (ret)
		goto power_down;
	priv->adda_powered = true;
	if (priv->adda_set_speaker) {
		ret = priv->adda_set_speaker(component->card, true);
		if (ret)
			goto power_down;
	}
	return 0;

power_down:
	adda_analog_off(priv->adda_analog);
	priv->adda_powered = false;
	regmap_clear_bits(map, ABB_ENABLE, BIT(0));
	regmap_clear_bits(map, DL_SRC_CTRL, BIT(0));
	regmap_clear_bits(map, UL_DL_CTRL, BIT(0));
	regmap_clear_bits(map, AFE_I2S_CON1, AFE_I2S_CON1_EN);
	regmap_set_bits(map, AUDIO_TOP_CON0, AUD_TCON0_PDN_DAC | AUD_TCON0_PDN_DAC_PREDIS);
	mt8516_afe_disable_apll(afe, apll);
	mt8516_afe_disable_main_clk(afe);
	return ret;
}

static const struct snd_soc_dai_ops adda_ops = {
	.probe = adda_dai_probe,
	.remove = adda_dai_remove,
	.hw_params = adda_params,
};
static struct snd_soc_dai_driver adda_dai = {
	.name = "INT ADDA",
	.id = MT8516_AFE_IO_INT_ADDA,
	.playback = {
		.stream_name = "INT ADDA Playback",
		.channels_min = 1, .channels_max = 2,
		.rates = SNDRV_PCM_RATE_8000_48000,
		.formats = SNDRV_PCM_FMTBIT_S16_LE,
	},
	.ops = &adda_ops,
};

static const struct snd_soc_dapm_widget adda_widgets[] = {
	SND_SOC_DAPM_DAC_E("Internal HP DAC", NULL, SND_SOC_NOPM, 0, 0,
			   adda_dac_event, SND_SOC_DAPM_PRE_PMU | SND_SOC_DAPM_POST_PMD),
};

static const struct snd_soc_dapm_route adda_routes[] = {
	{ "Internal HP DAC", NULL, "O03" },
	{ "Internal HP DAC", NULL, "O04" },
	{ "INT ADDA Playback", NULL, "Internal HP DAC" },
};

int mt8516_adda_register(struct mtk_base_afe *afe)
{
	struct mt8516_afe_private *priv = afe->platform_priv;
	struct mtk_base_afe_dai *dai;
	int ret;

	if (!of_property_present(afe->dev->of_node, "mediatek,apmixedsys"))
		return 0;
	priv->adda_analog = syscon_regmap_lookup_by_phandle(afe->dev->of_node, "mediatek,apmixedsys");
	if (IS_ERR(priv->adda_analog))
		return PTR_ERR(priv->adda_analog);
	if (regmap_get_max_register(priv->adda_analog) < CODEC_DL_CLOCK)
		return dev_err_probe(afe->dev, -EINVAL, "apmixedsys omits the DAC clock register\n");
	ret = regmap_read(priv->adda_analog, CODEC_HP, &priv->hp_gain);
	if (ret)
		return dev_err_probe(afe->dev, ret, "cannot read initial HP gain\n");
	priv->hp_gain &= HP_GAIN;
	priv->hp_charge_step = 1;
	if (of_property_present(afe->dev->of_node, "mediatek,headphone-cap-sel")) {
		ret = of_property_read_u32(afe->dev->of_node, "mediatek,headphone-cap-sel",
					   &priv->hp_charge_step);
		if (ret || !FIELD_FIT(DEPOP_CHARGE_STEP, priv->hp_charge_step))
			return dev_err_probe(afe->dev, -EINVAL, "invalid HP precharge setting\n");
	}
	dai = devm_kzalloc(afe->dev, sizeof(*dai), GFP_KERNEL);
	if (!dai)
		return -ENOMEM;
	dai->dai_drivers = &adda_dai;
	dai->num_dai_drivers = 1;
	dai->controls = adda_controls;
	dai->num_controls = ARRAY_SIZE(adda_controls);
	dai->dapm_widgets = adda_widgets;
	dai->num_dapm_widgets = ARRAY_SIZE(adda_widgets);
	dai->dapm_routes = adda_routes;
	dai->num_dapm_routes = ARRAY_SIZE(adda_routes);
	/* ASoC assigns the zero-ID DL1 its array index. Keep the memifs first. */
	list_add_tail(&dai->list, &afe->sub_dais);
	return 0;
}
