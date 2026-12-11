// SPDX-License-Identifier: GPL-2.0
#include <linux/bits.h>
#include <linux/clk.h>
#include <linux/io.h>
#include <linux/iopoll.h>
#include <linux/module.h>
#include <linux/of.h>
#include <linux/platform_device.h>
#include <sound/dmaengine_pcm.h>
#include <sound/soc.h>

#define DMIC_CR0		0x00
#define DMIC_GCR		0x04
#define DMIC_IMR		0x08
#define DMIC_ICR		0x0c
#define DMIC_DATA		0x30
#define DMIC_FIFO_CONTROL	0x34

/* Factory mic.ini specifies 27 dB. Each digital gain step is 3 dB. */
#define MINIS1_DMIC_GAIN	(27 / 3)

#define DMIC_RESET		BIT(31)
#define DMIC_FOUR_CHANNELS	(3 << 16)
#define DMIC_PACK		(BIT(12) | BIT(8))
#define DMIC_RATE_16KHZ		BIT(6)
#define DMIC_HIGH_PASS		BIT(2)
#define DMIC_ENABLE		BIT(0)
#define DMIC_NORMAL_CAPTURE	(DMIC_FOUR_CHANNELS | DMIC_PACK | \
				 DMIC_RATE_16KHZ | DMIC_HIGH_PASS)
#define DMIC_INTERRUPTS		GENMASK(5, 0)
#define DMIC_DMA_ENABLE		BIT(31)
#define DMIC_FIFO_THRESHOLD	16

struct x1830_dmic {
	void __iomem *base;
	struct clk_bulk_data clocks[2];
	struct snd_dmaengine_dai_dma_data capture_dma;
};

static int x1830_dmic_startup(struct snd_pcm_substream *stream,
			      struct snd_soc_dai *dai)
{
	struct x1830_dmic *dmic = snd_soc_dai_get_drvdata(dai);

	return clk_bulk_prepare_enable(ARRAY_SIZE(dmic->clocks), dmic->clocks);
}

static void x1830_dmic_shutdown(struct snd_pcm_substream *stream,
				 struct snd_soc_dai *dai)
{
	struct x1830_dmic *dmic = snd_soc_dai_get_drvdata(dai);

	writel(DMIC_NORMAL_CAPTURE, dmic->base + DMIC_CR0);
	writel(DMIC_FIFO_THRESHOLD, dmic->base + DMIC_FIFO_CONTROL);
	clk_bulk_disable_unprepare(ARRAY_SIZE(dmic->clocks), dmic->clocks);
}

static int x1830_dmic_prepare(struct snd_pcm_substream *stream,
			      struct snd_soc_dai *dai)
{
	struct x1830_dmic *dmic = snd_soc_dai_get_drvdata(dai);
	u32 status;
	int ret;

	writel(DMIC_INTERRUPTS, dmic->base + DMIC_IMR);
	writel(DMIC_INTERRUPTS, dmic->base + DMIC_ICR);
	writel(DMIC_NORMAL_CAPTURE | DMIC_RESET, dmic->base + DMIC_CR0);
	ret = readl_poll_timeout(dmic->base + DMIC_CR0, status,
				 !(status & DMIC_RESET), 10, 20000);
	if (ret)
		return ret;
	writel(MINIS1_DMIC_GAIN, dmic->base + DMIC_GCR);
	return 0;
}

static int x1830_dmic_trigger(struct snd_pcm_substream *stream, int cmd,
			      struct snd_soc_dai *dai)
{
	struct x1830_dmic *dmic = snd_soc_dai_get_drvdata(dai);

	switch (cmd) {
	case SNDRV_PCM_TRIGGER_START:
	case SNDRV_PCM_TRIGGER_RESUME:
	case SNDRV_PCM_TRIGGER_PAUSE_RELEASE:
		writel(DMIC_DMA_ENABLE | DMIC_FIFO_THRESHOLD,
		       dmic->base + DMIC_FIFO_CONTROL);
		writel(DMIC_NORMAL_CAPTURE | DMIC_ENABLE, dmic->base + DMIC_CR0);
		return 0;
	case SNDRV_PCM_TRIGGER_STOP:
	case SNDRV_PCM_TRIGGER_SUSPEND:
	case SNDRV_PCM_TRIGGER_PAUSE_PUSH:
		writel(DMIC_NORMAL_CAPTURE, dmic->base + DMIC_CR0);
		writel(DMIC_FIFO_THRESHOLD, dmic->base + DMIC_FIFO_CONTROL);
		return 0;
	default:
		return -EINVAL;
	}
}

static int x1830_dmic_dai_probe(struct snd_soc_dai *dai)
{
	struct x1830_dmic *dmic = snd_soc_dai_get_drvdata(dai);

	snd_soc_dai_init_dma_data(dai, NULL, &dmic->capture_dma);
	return 0;
}

static const struct snd_soc_dai_ops x1830_dmic_dai_ops = {
	.probe = x1830_dmic_dai_probe,
	.startup = x1830_dmic_startup,
	.shutdown = x1830_dmic_shutdown,
	.prepare = x1830_dmic_prepare,
	.trigger = x1830_dmic_trigger,
};

static struct snd_soc_dai_driver x1830_dmic_dai = {
	.name = "x1830-dmic",
	.capture = {
		.stream_name = "Digital Microphones",
		.channels_min = 4,
		.channels_max = 4,
		.rates = SNDRV_PCM_RATE_16000,
		.formats = SNDRV_PCM_FMTBIT_S16_LE,
	},
	.ops = &x1830_dmic_dai_ops,
};

static const struct snd_soc_component_driver x1830_dmic_component = {
	.name = "x1830-dmic",
};

static int x1830_dmic_probe(struct platform_device *pdev)
{
	struct device *dev = &pdev->dev;
	struct x1830_dmic *dmic;
	struct resource *res;
	int ret;

	dmic = devm_kzalloc(dev, sizeof(*dmic), GFP_KERNEL);
	if (!dmic)
		return -ENOMEM;

	dmic->base = devm_platform_get_and_ioremap_resource(pdev, 0, &res);
	if (IS_ERR(dmic->base))
		return PTR_ERR(dmic->base);

	dmic->clocks[0].id = "bus";
	dmic->clocks[1].id = "dmic";
	ret = devm_clk_bulk_get(dev, ARRAY_SIZE(dmic->clocks), dmic->clocks);
	if (ret)
		return dev_err_probe(dev, ret, "Unable to get DMIC clocks\n");

	/* Each receive word contains two packed S16_LE samples. */
	dmic->capture_dma.addr = res->start + DMIC_DATA;
	dmic->capture_dma.addr_width = DMA_SLAVE_BUSWIDTH_4_BYTES;
	dmic->capture_dma.flags = SND_DMAENGINE_PCM_DAI_FLAG_PACK;
	dmic->capture_dma.maxburst = DMIC_FIFO_THRESHOLD;
	platform_set_drvdata(pdev, dmic);

	ret = devm_snd_soc_register_component(dev, &x1830_dmic_component,
					      &x1830_dmic_dai, 1);
	if (ret)
		return ret;

	return devm_snd_dmaengine_pcm_register(dev, NULL, 0);
}

static const struct of_device_id x1830_dmic_of_match[] = {
	{ .compatible = "ingenic,x1830-dmic" },
	{}
};
MODULE_DEVICE_TABLE(of, x1830_dmic_of_match);

static struct platform_driver x1830_dmic_driver = {
	.probe = x1830_dmic_probe,
	.driver = {
		.name = "x1830-dmic",
		.of_match_table = x1830_dmic_of_match,
	},
};
module_platform_driver(x1830_dmic_driver);
MODULE_LICENSE("GPL");
