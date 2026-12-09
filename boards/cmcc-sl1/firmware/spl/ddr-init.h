#ifndef CMCC_SL1_DDR_INIT_H
#define CMCC_SL1_DDR_INIT_H

#define DDRCONF0  0x10207000u

#define SPCMD     0x10207060u
#define SPCMDRESP 0x10206088u

#define FREQ_CTRL 0x10000010u
#define FREQ_DATA 0x10000014u
#define GPT2_CTRL 0x10008020u
#define GPT2_CLK  0x10008024u
#define GPT2_CNT  0x10008028u
#define GPT2_CMP  0x1000802cu
#define SYS13M_HZ 13000000u

struct init_step {
    uint32_t address;
    uint32_t mask;
    uint32_t value;
};

static const struct init_step steps[] = {
#include "ddr-steps.inc"
};


static uint32_t counter(int use_gpt)
{
    uint64_t ticks;

    if (use_gpt)
        return readl(GPT2_CNT);
    __asm__ volatile("isb; mrs %0, cntpct_el0" : "=r"(ticks) :: "memory");
    return (uint32_t)ticks;
}

static int wait_us(uint32_t usec, uint32_t ticks_per_us, int use_gpt)
{
    uint32_t start = counter(use_gpt);
    uint32_t duration = usec * ticks_per_us;

    for (uint32_t checks = 0; checks < 1000000; checks++) {
        if (counter(use_gpt) - start >= duration)
            return 1;
    }
    return 0;
}

static size_t configure_ddr(uint32_t ticks_per_us, int use_gpt, uint32_t *pll_count)
{
    int meter_started = 0;

    for (size_t i = 0; i < sizeof(steps) / sizeof(steps[0]); i++) {
        const struct init_step *step = &steps[i];
        uint32_t value;

        if (step->address == 0) {
            if (!wait_us(step->value, ticks_per_us, use_gpt))
                return i + 1;
            continue;
        }

        value = step->value;
        if (step->mask != UINT32_MAX)
            value |= readl(step->address) & ~step->mask;
        if (step->address == FREQ_CTRL && meter_started) {
            *pll_count = readl(FREQ_DATA);
            meter_started = 0;
        }
        writel(value, step->address);
        if (step->address == FREQ_CTRL && (value & 0x8000u))
            meter_started = 1;

        if (step->address == SPCMD && (step->value & 1)) {
            uint32_t start = counter(use_gpt);
            unsigned int polls;

            for (polls = 0; polls < 100000; polls++) {
                if (readl(SPCMDRESP) & 1)
                    break;
                if (counter(use_gpt) - start >= 1000u * ticks_per_us)
                    return i + 1;
            }
            if (polls == 100000)
                return i + 1;
        }
    }
    return 0;
}

#endif
