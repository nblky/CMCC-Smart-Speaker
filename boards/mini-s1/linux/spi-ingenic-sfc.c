// SPDX-License-Identifier: GPL-2.0
/*
 * Ingenic X1830 SPI flash controller.
 * Based on the Ingenic-community Linux SFC driver.
 * Copyright (c) 2022 Zhou Yanjie <zhouyanjie@wanyeetech.com>
 */

#include <linux/bitfield.h>
#include <linux/clk.h>
#include <linux/io.h>
#include <linux/iopoll.h>
#include <linux/module.h>
#include <linux/of.h>
#include <linux/platform_device.h>
#include <linux/spi/spi-mem.h>

#define SFC_GLB             0x0000
#define SFC_DEV_CONF        0x0004
#define SFC_TRAN_CONF       0x0014
#define SFC_TRAN_LEN        0x002c
#define SFC_DEV_ADDR        0x0030
#define SFC_DEV_ADDR_PLUS   0x0048
#define SFC_TRIG            0x0064
#define SFC_SR              0x0068
#define SFC_SCR             0x006c
#define SFC_INTC            0x0070
#define SFC_CGE             0x0078
#define SFC_FIFO            0x1000

#define SFC_GLB_TX          BIT(13)
#define SFC_GLB_THRESHOLD   GENMASK(12, 7)
#define SFC_GLB_PHASES      GENMASK(5, 3)
#define SFC_DEV_IDLE_HIGH   GENMASK(2, 0)
#define SFC_TRAN_ADDR       GENMASK(28, 26)
#define SFC_TRAN_CMD        BIT(24)
#define SFC_TRAN_DUMMY      GENMASK(22, 17)
#define SFC_TRAN_DATA       BIT(16)
#define SFC_TRIG_FLUSH      BIT(2)
#define SFC_TRIG_STOP       BIT(1)
#define SFC_TRIG_START      BIT(0)
#define SFC_SR_FIFO_WORDS   GENMASK(22, 16)
#define SFC_SR_END          BIT(4)
#define SFC_SR_FIFO_ERROR   GENMASK(1, 0)
#define SFC_ALL_EVENTS      GENMASK(4, 0)

#define SFC_FIFO_WORDS      64
#define SFC_MAX_TRANSFER    (SFC_FIFO_WORDS / 2 * sizeof(u32))

struct ingenic_sfc {
	void __iomem *base;
	struct clk *clk;
};

static int ingenic_sfc_adjust_op_size(struct spi_mem *mem, struct spi_mem_op *op)
{
	op->data.nbytes = min_t(unsigned int, op->data.nbytes, SFC_MAX_TRANSFER);
	return 0;
}

static bool ingenic_sfc_supports_op(struct spi_mem *mem, const struct spi_mem_op *op)
{
	if (op->cmd.nbytes != 1 || op->addr.nbytes > 6 || op->dummy.nbytes > 7 ||
	    op->cmd.buswidth != 1 || op->addr.buswidth > 1 ||
	    op->dummy.buswidth > 1 || op->data.buswidth > 1)
		return false;

	return spi_mem_default_supports_op(mem, op);
}

static int ingenic_sfc_exec_op(struct spi_mem *mem, const struct spi_mem_op *op)
{
	struct ingenic_sfc *sfc = spi_controller_get_devdata(mem->spi->controller);
	void __iomem *base = sfc->base;
	unsigned int remaining = op->data.nbytes;
	u32 config, status;
	int ret;

	if (remaining > SFC_MAX_TRANSFER)
		return -EMSGSIZE;

	config = SFC_TRAN_CMD | op->cmd.opcode;
	config |= FIELD_PREP(SFC_TRAN_ADDR, op->addr.nbytes);
	config |= FIELD_PREP(SFC_TRAN_DUMMY, op->dummy.nbytes * 8);
	if (remaining)
		config |= SFC_TRAN_DATA;

	writel(SFC_TRIG_STOP, base + SFC_TRIG);
	writel(SFC_TRIG_FLUSH, base + SFC_TRIG);
	writel(SFC_ALL_EVENTS, base + SFC_SCR);
	writel(FIELD_PREP(SFC_GLB_THRESHOLD, SFC_FIFO_WORDS - 1) |
	       FIELD_PREP(SFC_GLB_PHASES, 1) |
	       (op->data.dir == SPI_MEM_DATA_OUT ? SFC_GLB_TX : 0), base + SFC_GLB);
	writel(config, base + SFC_TRAN_CONF);
	writel(lower_32_bits(op->addr.val), base + SFC_DEV_ADDR);
	writel(upper_32_bits(op->addr.val), base + SFC_DEV_ADDR_PLUS);
	writel(remaining, base + SFC_TRAN_LEN);
	writel(SFC_TRIG_START, base + SFC_TRIG);

	if (op->data.dir == SPI_MEM_DATA_OUT) {
		const u8 *buffer = op->data.buf.out;

		while (remaining) {
			unsigned int count = min(remaining, 4U);
			u32 word = 0;

			for (unsigned int i = 0; i < count; i++)
				word |= (u32)*buffer++ << (8 * i);
			writel(word, base + SFC_FIFO);
			remaining -= count;
		}
	}

	if (op->data.dir == SPI_MEM_DATA_IN) {
		u8 *buffer = op->data.buf.in;

		ret = readl_poll_timeout_atomic(base + SFC_SR, status,
				FIELD_GET(SFC_SR_FIFO_WORDS, status) >=
				DIV_ROUND_UP(remaining, sizeof(u32)) ||
				(status & (SFC_SR_END | SFC_SR_FIFO_ERROR)),
				1, 10000);
		if (ret)
			goto stop;
		if (status & SFC_SR_FIFO_ERROR) {
			ret = -EIO;
			goto stop;
		}

		while (remaining) {
			unsigned int count = min(remaining, 4U);
			u32 word = readl(base + SFC_FIFO);

			for (unsigned int i = 0; i < count; i++)
				*buffer++ = word >> (8 * i);
			remaining -= count;
		}
	}

	ret = readl_poll_timeout_atomic(base + SFC_SR, status,
			status & (SFC_SR_END | SFC_SR_FIFO_ERROR), 1, 10000);
	if (!ret && (status & SFC_SR_FIFO_ERROR))
		ret = -EIO;

stop:
	writel(SFC_TRIG_STOP, base + SFC_TRIG);
	writel(SFC_ALL_EVENTS, base + SFC_SCR);
	return ret;
}

static const struct spi_controller_mem_ops ingenic_sfc_mem_ops = {
	.adjust_op_size = ingenic_sfc_adjust_op_size,
	.supports_op = ingenic_sfc_supports_op,
	.exec_op = ingenic_sfc_exec_op,
};

static int ingenic_sfc_setup(struct spi_device *spi)
{
	struct ingenic_sfc *sfc = spi_controller_get_devdata(spi->controller);

	return clk_set_rate(sfc->clk, 2UL * spi->max_speed_hz);
}

static int ingenic_sfc_probe(struct platform_device *pdev)
{
	struct device *dev = &pdev->dev;
	struct spi_controller *ctlr;
	struct ingenic_sfc *sfc;

	ctlr = devm_spi_alloc_host(dev, sizeof(*sfc));
	if (!ctlr)
		return -ENOMEM;

	sfc = spi_controller_get_devdata(ctlr);
	sfc->base = devm_platform_ioremap_resource(pdev, 0);
	if (IS_ERR(sfc->base))
		return PTR_ERR(sfc->base);

	sfc->clk = devm_clk_get_enabled(dev, "sfc");
	if (IS_ERR(sfc->clk))
		return dev_err_probe(dev, PTR_ERR(sfc->clk), "cannot enable SFC clock\n");

	writel(SFC_ALL_EVENTS, sfc->base + SFC_INTC);
	writel(SFC_TRIG_STOP, sfc->base + SFC_TRIG);
	writel(0, sfc->base + SFC_CGE);
	writel(SFC_DEV_IDLE_HIGH, sfc->base + SFC_DEV_CONF);

	ctlr->bus_num = -1;
	ctlr->num_chipselect = 1;
	ctlr->mem_ops = &ingenic_sfc_mem_ops;
	ctlr->setup = ingenic_sfc_setup;
	device_set_node(&ctlr->dev, dev_fwnode(dev));

	return devm_spi_register_controller(dev, ctlr);
}

static const struct of_device_id ingenic_sfc_of_match[] = {
	{ .compatible = "ingenic,x1830-sfc" },
	{}
};
MODULE_DEVICE_TABLE(of, ingenic_sfc_of_match);

static struct platform_driver ingenic_sfc_driver = {
	.probe = ingenic_sfc_probe,
	.driver = {
		.name = "ingenic-sfc",
		.of_match_table = ingenic_sfc_of_match,
	},
};
module_platform_driver(ingenic_sfc_driver);

MODULE_LICENSE("GPL");
MODULE_DESCRIPTION("Ingenic X1830 SPI flash controller");
