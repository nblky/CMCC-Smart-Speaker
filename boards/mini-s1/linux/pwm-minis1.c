// SPDX-License-Identifier: GPL-2.0-only
#include <linux/clk.h>
#include <linux/gpio/consumer.h>
#include <linux/io.h>
#include <linux/math64.h>
#include <linux/mfd/ingenic-tcu.h>
#include <linux/module.h>
#include <linux/pinctrl/consumer.h>
#include <linux/platform_device.h>
#include <linux/pwm.h>

#define MINIS1_PWM_CHANNELS	3
#define MINIS1_TCU_EXT		BIT(2)
#define MINIS1_TCU_PWM_OFFSET	0x10

struct minis1_pwm {
	void __iomem *base;
	unsigned long rate;
	struct gpio_desc *gpio[MINIS1_PWM_CHANNELS];
	struct pinctrl *pinctrl;
	struct pinctrl_state *idle;
	struct pinctrl_state *output[MINIS1_PWM_CHANNELS];
};

static int minis1_pwm_apply(struct pwm_chip *chip, struct pwm_device *pwm,
			   const struct pwm_state *state)
{
	struct minis1_pwm *tcu = pwmchip_get_drvdata(chip);
	void __iomem *base = tcu->base;
	unsigned int channel = pwm->hwpwm;
	u32 mask = BIT(channel);
	void __iomem *tcsr = base + (TCU_REG_TCSRc(channel) - MINIS1_TCU_PWM_OFFSET);
	u32 control = MINIS1_TCU_EXT | TCU_TCSR_PWM_SD;
	u64 period, duty, compare;
	bool running, initial_high;
	int err;

	if (state->period > div_u64((u64)U16_MAX * NSEC_PER_SEC, tcu->rate))
		return -ERANGE;

	period = div_u64(state->period * tcu->rate, NSEC_PER_SEC);
	duty = div_u64(state->duty_cycle * tcu->rate, NSEC_PER_SEC);
	if (period < 2)
		return -EINVAL;

	running = state->enabled && duty > 0 && duty < period;
	initial_high = state->polarity == PWM_POLARITY_INVERSED;
	if (!running) {
		bool fully_on = state->enabled && duty == period;

		/* The factory switches the pin to GPIO at both duty endpoints. */
		err = pinctrl_select_state(tcu->pinctrl, tcu->idle);
		if (err)
			return err;
		err = gpiod_direction_output_raw(tcu->gpio[channel], initial_high ^ fully_on);
		if (err)
			return err;
	} else {
		err = pinctrl_select_state(tcu->pinctrl, tcu->output[channel]);
		if (err)
			return err;
	}

	if (initial_high)
		control |= TCU_TCSR_PWM_INITL_HIGH;
	compare = period - duty;

	/*
	 * Match the factory TCU sequence. Drop PWM_EN before stopping the
	 * counter, so an abrupt stop cannot retain the active output level.
	 * The inactive level precedes the duty edge in each period.
	 */
	writel(mask, base + (TCU_REG_TSCR - MINIS1_TCU_PWM_OFFSET));
	writel(readl(tcsr) & ~TCU_TCSR_PWM_EN, tcsr);
	writel(mask, base + (TCU_REG_TECR - MINIS1_TCU_PWM_OFFSET));
	writel(control, tcsr);
	writel(0, base + (TCU_REG_TCNTc(channel) - MINIS1_TCU_PWM_OFFSET));
	writel(period, base + (TCU_REG_TDFRc(channel) - MINIS1_TCU_PWM_OFFSET));
	writel(compare, base + (TCU_REG_TDHRc(channel) - MINIS1_TCU_PWM_OFFSET));

	if (running) {
		writel(control | TCU_TCSR_PWM_EN, tcsr);
		writel(mask, base + (TCU_REG_TESR - MINIS1_TCU_PWM_OFFSET));
	}

	return 0;
}

static const struct pwm_ops minis1_pwm_ops = {
	.apply = minis1_pwm_apply,
};

static int minis1_pwm_probe(struct platform_device *pdev)
{
	struct device *dev = &pdev->dev;
	struct pwm_chip *chip;
	struct minis1_pwm *tcu;
	struct clk *clk;
	static const char * const outputs[] = { "pwm0", "pwm1", "pwm2" };
	unsigned int channel;

	chip = devm_pwmchip_alloc(dev, MINIS1_PWM_CHANNELS, sizeof(*tcu));
	if (IS_ERR(chip))
		return PTR_ERR(chip);

	tcu = pwmchip_get_drvdata(chip);
	tcu->base = devm_platform_ioremap_resource(pdev, 0);
	if (IS_ERR(tcu->base))
		return PTR_ERR(tcu->base);

	tcu->pinctrl = devm_pinctrl_get(dev);
	if (IS_ERR(tcu->pinctrl))
		return dev_err_probe(dev, PTR_ERR(tcu->pinctrl), "Could not get PWM pinctrl\n");

	tcu->idle = pinctrl_lookup_state(tcu->pinctrl, PINCTRL_STATE_DEFAULT);
	if (IS_ERR(tcu->idle))
		return dev_err_probe(dev, PTR_ERR(tcu->idle), "Missing GPIO pinctrl state\n");

	for (channel = 0; channel < MINIS1_PWM_CHANNELS; channel++) {
		tcu->gpio[channel] = devm_gpiod_get_index(dev, "pwm", channel, GPIOD_OUT_LOW);
		if (IS_ERR(tcu->gpio[channel]))
			return dev_err_probe(dev, PTR_ERR(tcu->gpio[channel]), "Could not get PWM endpoint GPIO\n");
		tcu->output[channel] = pinctrl_lookup_state(tcu->pinctrl, outputs[channel]);
		if (IS_ERR(tcu->output[channel]))
			return dev_err_probe(dev, PTR_ERR(tcu->output[channel]), "Missing PWM pinctrl state\n");
	}

	clk = devm_clk_get_enabled(dev, "tcu");
	if (IS_ERR(clk))
		return dev_err_probe(dev, PTR_ERR(clk), "Could not enable TCU clock\n");

	clk = devm_clk_get_enabled(dev, "ext");
	if (IS_ERR(clk))
		return dev_err_probe(dev, PTR_ERR(clk), "Could not enable external clock\n");

	tcu->rate = clk_get_rate(clk);
	if (!tcu->rate)
		return -EINVAL;

	chip->ops = &minis1_pwm_ops;
	return devm_pwmchip_add(dev, chip);
}

static const struct of_device_id minis1_pwm_of_match[] = {
	{ .compatible = "baidu,minis1-tcu-pwm" },
	{ }
};
MODULE_DEVICE_TABLE(of, minis1_pwm_of_match);

static struct platform_driver minis1_pwm_driver = {
	.probe = minis1_pwm_probe,
	.driver = {
		.name = "minis1-pwm",
		.of_match_table = minis1_pwm_of_match,
	},
};
module_platform_driver(minis1_pwm_driver);

MODULE_DESCRIPTION("DuerOS MINI-S1 TCU PWM outputs");
MODULE_LICENSE("GPL");
