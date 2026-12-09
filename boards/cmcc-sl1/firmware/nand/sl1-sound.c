// SPDX-License-Identifier: GPL-2.0-only
/* CMCC SL1 microphone array and internal DAC to HT6872 speaker amplifier. */
#include <linux/clk.h>
#include <linux/delay.h>
#include <linux/iopoll.h>
#include <linux/gpio/consumer.h>
#include <linux/module.h>
#include <linux/regulator/consumer.h>
#include <linux/of.h>
#include <linux/of_address.h>
#include <linux/platform_device.h>
#include <sound/soc.h>
#include "../common/mtk-base-afe.h"
#include "mt8516-afe-common.h"

struct sl1_card {
	struct snd_soc_card card;
	struct regulator *amp_supply;
	struct gpio_desc *amp_enable;
	u32 hp_settle_ms;
	u32 amp_warmup_us;
	struct snd_soc_dai_link links[4];
	struct snd_soc_dai_link_component cpu[4];
	struct snd_soc_dai_link_component platform[4];
};

/* MT8516 BSI serial transactions used by the BSP for the analog audio XO. */
#define BSI_CON              0x000
#define BSI_WRDAT_CON        0x004
#define BSI_WRDAT            0x008
#define BSI_RDCON            0xc40
#define BSI_RDADDR_CON       0xc44
#define BSI_RDADDR           0xc48
#define BSI_RDCS_CON         0xc4c
#define BSI_RDDAT            0xc50
#define BSI_START            BIT(19)
#define BSI_READY            BIT(31)
#define XO_MODE              0x25
#define XO_MODE_AUDIO_26M    BIT(12)
#define XO_LATCH             0x29
#define XO_LATCH_UPDATE      BIT(0)

static int sl1_xo_read(void __iomem *bsi, u8 reg, u16 *data)
{
	u32 status;
	int ret;

	writel(0x9f8b, bsi + BSI_RDCON);
	writel(0x0902, bsi + BSI_RDADDR_CON);
	writel(BIT(8) | reg, bsi + BSI_RDADDR);
	writel(0, bsi + BSI_RDCS_CON);
	writel(BSI_START | 0x9f8b, bsi + BSI_RDCON);
	ret = readl_poll_timeout(bsi + BSI_RDCON, status, status & BSI_READY, 5, 10000);
	if (!ret)
		*data = readl(bsi + BSI_RDDAT);
	return ret;
}

static int sl1_xo_write(void __iomem *bsi, u8 reg, u16 value)
{
	u32 status;
	u16 actual;
	int ret;

	writel(0x1d00, bsi + BSI_WRDAT_CON);
	writel(((u32)reg << 20) | value, bsi + BSI_WRDAT);
	writel(BSI_START | 0x401, bsi + BSI_CON);
	ret = readl_poll_timeout(bsi + BSI_CON, status, status & BSI_READY, 5, 10000);
	if (ret)
		return ret;
	ret = sl1_xo_read(bsi, reg, &actual);
	return ret ? ret : (actual == value ? 0 : -EIO);
}

static int sl1_xo_select_audio(struct device *dev, void __iomem *bsi)
{
	u16 mode, latch;
	int ret;

	ret = sl1_xo_read(bsi, XO_MODE, &mode);
	if (ret)
		return ret;
	ret = sl1_xo_read(bsi, XO_LATCH, &latch);
	if (ret)
		return ret;
	if (latch & XO_LATCH_UPDATE)
		return -EBUSY;
	if (!(mode & XO_MODE_AUDIO_26M))
		return 0;

	ret = sl1_xo_write(bsi, XO_MODE, mode & ~XO_MODE_AUDIO_26M);
	if (!ret) {
		ret = sl1_xo_write(bsi, XO_LATCH, latch | XO_LATCH_UPDATE);
		usleep_range(100, 150);
		if (!ret)
			ret = sl1_xo_write(bsi, XO_LATCH, latch);
	}
	if (ret) {
		int restore_latch = sl1_xo_write(bsi, XO_LATCH, latch);
		int restore_mode = sl1_xo_write(bsi, XO_MODE, mode);

		if (restore_latch || restore_mode)
			dev_err(dev, "XO restore failed, latch %d mode %d\n",
				restore_latch, restore_mode);
	} else {
		dev_info(dev, "enabled analog audio 26 MHz reference\n");
	}
	return ret;
}

static int sl1_audio_xo_init(struct device *dev)
{
	struct device_node *node __free(device_node) =
		of_parse_phandle(dev->of_node, "mediatek,audio-xo", 0);
	struct clk_bulk_data clocks[] = { { .id = "bsi" }, { .id = "rgbsi" } };
	struct resource res;
	void __iomem *bsi;
	int ret;

	if (!node)
		return of_property_present(dev->of_node, "mediatek,audio-xo") ? -EINVAL : 0;
	ret = of_address_to_resource(node, 0, &res);
	if (ret)
		return ret;
	bsi = devm_ioremap_resource(dev, &res);
	if (IS_ERR(bsi))
		return PTR_ERR(bsi);
	ret = clk_bulk_get(dev, ARRAY_SIZE(clocks), clocks);
	if (ret)
		return ret;
	ret = clk_bulk_prepare_enable(ARRAY_SIZE(clocks), clocks);
	if (!ret) {
		ret = sl1_xo_select_audio(dev, bsi);
		clk_bulk_disable_unprepare(ARRAY_SIZE(clocks), clocks);
	}
	clk_bulk_put(ARRAY_SIZE(clocks), clocks);
	return ret;
}

/* Called at the analog DAC boundaries. The FE and BE can transition in
 * separate DAPM passes, so a card-level Speaker event cannot order these pins.
 */
static int sl1_set_speaker(struct snd_soc_card *card, bool enable)
{
	struct sl1_card *priv = snd_soc_card_get_drvdata(card);
	int ret;

	if (enable) {
		ret = regulator_enable(priv->amp_supply);
		if (ret)
			return ret;
		msleep(priv->hp_settle_ms);
		gpiod_set_value_cansleep(priv->amp_enable, 1);
		fsleep(priv->amp_warmup_us);
		return 0;
	}

	gpiod_set_value_cansleep(priv->amp_enable, 0);
	msleep(80); /* mute the speaker before removing the DAC bias */
	return regulator_disable(priv->amp_supply);
}

static struct mt8516_afe_private *sl1_link_afe(struct snd_soc_pcm_runtime *rtd)
{
	struct mtk_base_afe *afe = snd_soc_dai_get_drvdata(snd_soc_rtd_to_cpu(rtd, 0));

	return afe->platform_priv;
}

static int sl1_dac_init(struct snd_soc_pcm_runtime *rtd)
{
	sl1_link_afe(rtd)->adda_set_speaker = sl1_set_speaker;
	return 0;
}

static void sl1_dac_exit(struct snd_soc_pcm_runtime *rtd)
{
	sl1_link_afe(rtd)->adda_set_speaker = NULL;
}

static const struct snd_soc_dapm_widget sl1_widgets[] = {
	SND_SOC_DAPM_SPK("Speaker", NULL),
};

static const struct snd_soc_dapm_route sl1_routes[] = {
	{ "Speaker", NULL, "INT ADDA Playback" },
};

static void sl1_put_platform(void *node)
{
	of_node_put(node);
}

static void sl1_put_codecs(void *link)
{
	snd_soc_of_put_dai_link_codecs(link);
}

static int sl1_capture_startup(struct snd_pcm_substream *sub)
{
	return snd_pcm_hw_constraint_single(sub->runtime, SNDRV_PCM_HW_PARAM_CHANNELS, 8);
}

static const struct snd_soc_ops sl1_capture_ops = { .startup = sl1_capture_startup };

static int sl1_sound_probe(struct platform_device *pdev)
{
	struct device *dev = &pdev->dev;
	struct sl1_card *priv = devm_kzalloc(dev, sizeof(*priv), GFP_KERNEL);
	struct device_node *afe;
	struct device_node *codec __free(device_node) = of_get_child_by_name(dev->of_node, "codec");
	unsigned int num_links = of_property_present(dev->of_node, "amp-enable-gpios") ? 4 : 2;
	int ret;

	if (!priv || !codec)
		return priv ? -EINVAL : -ENOMEM;
	afe = of_parse_phandle(dev->of_node, "mediatek,platform", 0);
	if (!afe)
		return -EINVAL;
	ret = devm_add_action_or_reset(dev, sl1_put_platform, afe);
	if (ret)
		return ret;
	for (int i = 0; i < num_links; i++) {
		struct snd_soc_dai_link *link = &priv->links[i];
		priv->cpu[i].of_node = afe;
		priv->platform[i].of_node = afe;
		link->cpus = &priv->cpu[i];
		link->num_cpus = 1;
		link->platforms = &priv->platform[i];
		link->num_platforms = 1;
		link->capture_only = i < 2;
		link->playback_only = i >= 2;
		link->id = i;
	}
	priv->cpu[0].dai_name = "TDM_IN";
	priv->links[0].name = "Microphone Capture";
	priv->links[0].stream_name = "Microphone Capture";
	priv->links[0].dynamic = 1;
	priv->links[0].dpcm_merged_format = 1;
	priv->links[0].dpcm_merged_rate = 1;
	priv->links[0].ops = &sl1_capture_ops;
	priv->links[0].codecs = &snd_soc_dummy_dlc;
	priv->links[0].num_codecs = 1;
	priv->cpu[1].dai_name = "TDM_IN_IO";
	priv->links[1].name = "Microphone TDM";
	priv->links[1].no_pcm = 1;
	priv->links[1].dai_fmt = SND_SOC_DAIFMT_DSP_B | SND_SOC_DAIFMT_NB_NF | SND_SOC_DAIFMT_CBC_CFC;
	ret = snd_soc_of_get_dai_link_codecs(dev, codec, &priv->links[1]);
	if (ret)
		return ret;
	ret = devm_add_action_or_reset(dev, sl1_put_codecs, &priv->links[1]);
	if (ret)
		return ret;
	if (num_links == 4) {
		priv->amp_warmup_us = 40000;
		if (of_property_present(dev->of_node, "mediatek,hp-spk-amp-warmup-time-us")) {
			ret = of_property_read_u32(dev->of_node, "mediatek,hp-spk-amp-warmup-time-us",
						   &priv->amp_warmup_us);
			if (ret)
				return dev_err_probe(dev, ret, "invalid amplifier warmup time\n");
		}
		priv->hp_settle_ms = 350;
		if (of_property_present(dev->of_node, "cmcc,hp-settle-ms")) {
			ret = of_property_read_u32(dev->of_node, "cmcc,hp-settle-ms",
						   &priv->hp_settle_ms);
			if (ret || priv->hp_settle_ms > 1000)
				return dev_err_probe(dev, -EINVAL, "invalid HP settling time\n");
		}
		priv->amp_enable = devm_gpiod_get(dev, "amp-enable", GPIOD_OUT_LOW);
		if (IS_ERR(priv->amp_enable))
			return dev_err_probe(dev, PTR_ERR(priv->amp_enable), "amp enable GPIO\n");
		priv->amp_supply = devm_regulator_get(dev, "extamp");
		if (IS_ERR(priv->amp_supply))
			return dev_err_probe(dev, PTR_ERR(priv->amp_supply), "amp supply\n");
		ret = sl1_audio_xo_init(dev);
		if (ret)
			return dev_err_probe(dev, ret, "audio XO reference\n");
		priv->cpu[2].dai_name = "DL1";
		priv->links[2].name = "Speaker Playback";
		priv->links[2].stream_name = "Speaker Playback";
		priv->links[2].dynamic = 1;
		priv->links[2].dpcm_merged_format = 1;
		priv->links[2].dpcm_merged_rate = 1;
		priv->cpu[3].dai_name = "INT ADDA";
		priv->links[3].name = "Internal DAC";
		priv->links[3].no_pcm = 1;
		priv->links[3].init = sl1_dac_init;
		priv->links[3].exit = sl1_dac_exit;
		for (int i = 2; i < 4; i++) {
			priv->links[i].codecs = &snd_soc_dummy_dlc;
			priv->links[i].num_codecs = 1;
			priv->links[i].ignore_pmdown_time = 1;
		}
		priv->card.dapm_widgets = sl1_widgets;
		priv->card.num_dapm_widgets = ARRAY_SIZE(sl1_widgets);
		priv->card.dapm_routes = sl1_routes;
		priv->card.num_dapm_routes = ARRAY_SIZE(sl1_routes);
	}
	snd_soc_card_set_drvdata(&priv->card, priv);
	priv->card.name = "CMCC SL1";
	priv->card.owner = THIS_MODULE;
	priv->card.dev = dev;
	priv->card.dai_link = priv->links;
	priv->card.num_links = num_links;
	return devm_snd_soc_register_card(dev, &priv->card);
}

static const struct of_device_id sl1_sound_of[] = {
	{ .compatible = "cmcc,sl1-audio" }, {}
};
MODULE_DEVICE_TABLE(of, sl1_sound_of);
static struct platform_driver sl1_sound_driver = {
	.driver = { .name = "cmcc-sl1-audio", .of_match_table = sl1_sound_of },
	.probe = sl1_sound_probe,
};
module_platform_driver(sl1_sound_driver);
MODULE_LICENSE("GPL");
