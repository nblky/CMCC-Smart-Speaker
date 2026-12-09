/*
 * The SRAM probe reuses the MIT-licensed MUSB transport from
 * duanyudan86/mt8516-speaker-firmware's tools/nand-reader.
 */
#define reader_main unused_nand_reader
#include "nand_reader.c"
#undef reader_main

#include "ddr-test.h"
#include "ddr-init.h"

#define EMI_CONA  0x10205000u
#define DRAMC_CONF1 0x10207004u
#define DRAMC_DRV_A8 0x102078a8u
#define DRAMC_DRV_AC 0x102078acu
#define STOCK_DRIVE_P 7u
#define STOCK_DRIVE_N 6u
#define WDT_LENGTH   (WDT_BASE + 0x04u)
#define WDT_RESTART  (WDT_BASE + 0x08u)
#define WDT_SWRST    (WDT_BASE + 0x14u)
#define WDT_MODE_KEY 0x22000000u
#define WDT_MODE_EN  (1u << 0)
#define WDT_MODE_EXT (1u << 2)
#define WDT_RESTART_KEY 0x1971u
#define WDT_SWRST_KEY   0x1209u
#define WDT_TIMEOUT_SECONDS 12u
#define UBOOT_TIMEOUT_SECONDS 30u
#define SCRATCH_BASE 0x40080000u
#define SCRATCH_SIZE 0x00080000u
#define EXTENDED_BASE 0x40800000u
#define EXTENDED_SIZE 0x00800000u
#define UBOOT_STACK_TEST_BASE 0x47800000u
#define UBOOT_STACK_TEST_SIZE 0x00400000u
#define UBOOT_RELOC_TEST_BASE 0x47c00000u
#define UBOOT_RELOC_TEST_SIZE 0x00100000u
#define UBOOT_LOAD_LIMIT 0x00080000u
#define USB_POWER_REG (MUSB_BASE + 1u)
#define USB_POWER_SOFTCONN (1u << 6)
#define PROBE_MAGIC  0x33524444u /* DDR3 */
#define START_WORD   0x444c4f43u /* COLD */
#define TEST_WORD    0x54534554u /* TEST */
#define COMPARE_WORD 0x504d4f43u /* COMP */
#define EXTENDED_WORD 0x45444957u /* WIDE */
#define UBOOT_WORD    0x544f4f42u /* BOOT */
#define UBOOT_FIT_WORD 0x54494655u /* UFIT */
#define UBOOT_DDR_TEST_WORD 0x48474948u /* HIGH */
#define READ_LATENCY_WORD 0x54414c52u /* RLAT */
#define PTE_WIDTH_WORD 0x48544457u /* WDTH */
#define TX_PHASE_WORD 0x48505854u /* TXPH */
#define TX_LANES_WORD 0x454e414cu /* LANE */
#define DRAMC_DATLAT 0x10207844u
#define DATLAT_FIELDS 0x7c001f1fu
#define PTE_TEST_SIZE 0x00100000u
#define PTE_TEST_PASSES 8u
#define TX_PHASE_FIELDS 0x003f3f00u

struct ddr_register {
    uint32_t address;
    uint32_t value;
};

/* This diagnostic uses the trained register values read from this CMCC_SL1. */
static const struct ddr_register stock_rx_gating[] = {
    {0x10207a04u, 0x00220000u}, /* Rank 0 DQSIEN */
    {0x10207a24u, 0x00101111u}, /* Rank 0 DQS gating coarse delay */
    {0x10207a28u, 0x00036464u}, /* Rank 0 DQS gating fine delay */
    {0x10207204u, 0x00015e00u}, /* STBCAL1 */
    {0x10207200u, 0xb0300000u}, /* STBCAL */
};

static const struct ddr_register stock_dq_delays[] = {
    {0x102078a4u, 0x33221100u}, /* DQS output phase */
    {0x10207a2cu, 0x03110322u}, /* Rank 0 DQ output phase */
    {0x10207a30u, 0x03110322u},
    {0x10207a34u, 0x01227700u},
    {0x10207a38u, 0x01227700u},
    {0x10211e08u, 0x0a0a0b0bu}, /* Rank 0 PHY byte lane 0 */
    {0x10211e0cu, 0x0a0a0b0bu},
    {0x10211e10u, 0x0d0d0d0du},
    {0x10211e14u, 0x0d0d0d0du},
    {0x10211e18u, 0x00000b0bu},
    {0x10211e1cu, 0x20303000u},
    {0x10211e58u, 0x0e0e0d0du}, /* Rank 0 PHY byte lane 1 */
    {0x10211e5cu, 0x0b0b0c0cu},
    {0x10211e60u, 0x0c0c0e0eu},
    {0x10211e64u, 0x0e0e0e0eu},
    {0x10211e68u, 0x00000d0du},
    {0x10211e6cu, 0x1d2e2e00u},
};

static void reply(uint32_t phase, uint32_t status, uint32_t detail)
{
    uint32_t packet[] = {PROBE_MAGIC, phase, status, detail};

    usb_send(packet, sizeof(packet));
}

static void apply_registers(const struct ddr_register *registers, size_t count)
{
    for (size_t i = 0; i < count; i++)
        writel(registers[i].value, registers[i].address);
}

static void update_register(uint32_t address, uint32_t mask, uint32_t value)
{
    writel((readl(address) & ~mask) | value, address);
}

static void update_phy_pair(uint32_t offset, uint32_t mask, uint32_t value)
{
    update_register(0x10211000u + offset, mask, value);
    update_register(0x10212000u + offset, mask, value);
}

/* The board's DATLAT setter resets the receive path before testing a tap. */
static int set_read_latency(uint32_t fields, uint32_t ticks_per_us, int use_gpt)
{
    const uint32_t ctrl64 = readl(0x10207064u);
    const uint32_t ctrlc8 = readl(0x102070c8u);
    const uint32_t ctrld0 = readl(0x102070d0u);

    update_register(DRAMC_DATLAT, DATLAT_FIELDS, fields & DATLAT_FIELDS);
    writel(ctrl64 | 0x20000000u, 0x10207064u);
    writel(ctrlc8 | 0x11000000u, 0x102070c8u);
    writel(ctrld0 & ~0x00700080u, 0x102070d0u);
    int delay_ok = wait_us(4, ticks_per_us, use_gpt);
    update_register(DDRCONF0, 2, 2);
    update_register(DDRCONF0, 1, 1);
    update_phy_pair(0x2a0, 2, 2);
    update_phy_pair(0x0a4, 0x110, 0);
    update_phy_pair(0x124, 0x110, 0);
    if (!wait_us(1, ticks_per_us, use_gpt))
        delay_ok = 0;
    update_phy_pair(0x124, 0x110, 0x110);
    update_phy_pair(0x0a4, 0x110, 0x110);
    update_phy_pair(0x2a0, 2, 0);
    update_register(DDRCONF0, 1, 0);
    update_register(DDRCONF0, 2, 0);
    writel(ctrl64, 0x10207064u);
    writel(ctrlc8, 0x102070c8u);
    writel(ctrld0, 0x102070d0u);
    return delay_ok;
}

/* Only the two scratch buffers are written, once at the initial timing. */
static uint64_t latency_pattern(uint32_t index, uint32_t base)
{
    const uint32_t mix = (base ^ index) * 0x9e3779b1u;

    switch (index & 7u) {
    case 0: return UINT64_C(0xaaaaaaaaaaaaaaaa);
    case 1: return UINT64_C(0x5555555555555555);
    case 2: return 0;
    case 3: return UINT64_MAX;
    default: return ((uint64_t)mix << 32) | (uint32_t)~mix;
    }
}

static void sample_read_latency(uint32_t label, int fill)
{
    static const uint32_t bases[] = {EXTENDED_BASE, UBOOT_RELOC_TEST_BASE};
    uint32_t errors[2] = {0};
    uint64_t differences = 0;

    reply(16, label, readl(DRAMC_DATLAT));
    for (size_t region = 0; region < 2; region++) {
        volatile uint64_t *memory = (volatile uint64_t *)(uintptr_t)bases[region];
        const size_t words = 65536u / sizeof(*memory);
        if (fill) {
            for (size_t i = 0; i < words; i++)
                memory[i] = latency_pattern(i, bases[region]);
            dsb_sy();
        }
        for (size_t i = 0; i < words; i++) {
            uint64_t diff = memory[i] ^ latency_pattern(i, bases[region]);
            differences |= diff;
            errors[region] += diff != 0;
        }
    }
    reply(17, errors[0], errors[1]);
    reply(18, (uint32_t)differences, (uint32_t)(differences >> 32));
}

static uint32_t datlat_fields(uint32_t tap)
{
    const uint32_t delay = tap - 4;

    return tap | (delay << 8) | (delay << 26);
}

static void scan_read_latency(uint32_t ticks_per_us, int use_gpt)
{
    const uint32_t original = readl(DRAMC_DATLAT);
    const int center = original & 31u;
    int ok = 1;

    sample_read_latency(32, 1);
    for (int step = 0; step <= 62; step++) {
        int tap = center + ((step & 1) ? -(step + 1) / 2 : step / 2);
        if (tap < 5 || tap > 31)
            continue;
        writel(WDT_RESTART_KEY, WDT_RESTART);
        ok = set_read_latency(datlat_fields((uint32_t)tap), ticks_per_us, use_gpt);
        if (!ok)
            break;
        sample_read_latency((uint32_t)tap, 0);
    }
    if (set_read_latency(original, ticks_per_us, use_gpt) && ok)
        sample_read_latency(33, 0);
    else
        reply(16, 34, readl(DRAMC_DATLAT));
}

struct pte_width_result {
    uint32_t errors;
    uint32_t first_pass;
    uint32_t first_offset;
    uint64_t expected;
    uint64_t observed;
    uint64_t mask;
};

static uint64_t pte_pattern(unsigned int pass, size_t word)
{
    const uint64_t base = UINT64_C(0x00e8000040280707);
    const uint64_t bit19 = UINT64_C(1) << 19;

    return base ^ ((pass & 2u) ? bit19 : 0) ^
           (((pass & 4u) && (word & 1u)) ? bit19 : 0);
}

static int test_pte_width(uintptr_t base, int wide_write,
                          uint32_t ticks_per_us, int use_gpt)
{
    struct pte_width_result results[2];
    volatile uint64_t *const words = (volatile uint64_t *)base;
    volatile uint32_t *const halves = (volatile uint32_t *)base;
    const size_t count = PTE_TEST_SIZE / sizeof(*words);

    results[0].errors = results[1].errors = 0;
    results[0].mask = results[1].mask = 0;
    for (unsigned int pass = 0; pass < PTE_TEST_PASSES; pass++) {
        writel(WDT_RESTART_KEY, WDT_RESTART);
        for (size_t word = 0; word < count; word++) {
            const uint64_t expected = pte_pattern(pass, word);

            if (wide_write) {
                words[word] = expected;
            } else {
                halves[2 * word] = (uint32_t)expected;
                halves[2 * word + 1] = (uint32_t)(expected >> 32);
            }
        }
        dsb_sy();
        if ((pass & 1u) && !wait_us(1000, ticks_per_us, use_gpt)) {
            reply(20, 2, 0);
            return 0;
        }
        /* Alternate which reader sees each fill first. */
        for (unsigned int order = 0; order < 2; order++) {
            const unsigned int wide_read = order ^ (pass & 1u) ^ (unsigned int)wide_write;
            struct pte_width_result *result = &results[wide_read];
            for (size_t word = 0; word < count; word++) {
                const uint64_t expected = pte_pattern(pass, word);
                uint64_t observed;

                if (wide_read) {
                    observed = words[word];
                } else {
                    const uint32_t low = halves[2 * word];
                    const uint32_t high = halves[2 * word + 1];

                    observed = ((uint64_t)high << 32) | low;
                }
                if (expected == observed)
                    continue;
                if (result->errors++ == 0) {
                    result->first_pass = pass;
                    result->first_offset = (uint32_t)(word * sizeof(*words));
                    result->expected = expected;
                    result->observed = observed;
                }
                result->mask |= expected ^ observed;
            }
        }
    }

    reply(20, wide_write ? 64 : 32, (uint32_t)base);
    for (unsigned int wide_read = 0; wide_read < 2; wide_read++) {
        const struct pte_width_result *result = &results[wide_read];

        reply(21, wide_read ? 64 : 32, result->errors);
        reply(18, (uint32_t)result->mask, (uint32_t)(result->mask >> 32));
        if (result->errors) {
            reply(22, result->first_pass, result->first_offset);
            reply(23, (uint32_t)result->expected, (uint32_t)(result->expected >> 32));
            reply(24, (uint32_t)result->observed, (uint32_t)(result->observed >> 32));
        }
    }
    return 1;
}

static void compare_pte_width(uint32_t ticks_per_us, int use_gpt)
{
    static const uintptr_t bases[] = {0x47c00000u, 0x46d00000u, EXTENDED_BASE};
    const uint32_t original = readl(DRAMC_DATLAT);
    const uint32_t taps[] = {original & 31u, 20};

    for (size_t timing = 0; timing < sizeof(taps) / sizeof(*taps); timing++) {
        if (timing && !set_read_latency(datlat_fields(taps[timing]), ticks_per_us, use_gpt)) {
            reply(19, 1, readl(DRAMC_DATLAT));
            set_read_latency(original, ticks_per_us, use_gpt);
            return;
        }
        reply(19, 0, readl(DRAMC_DATLAT));
        for (size_t region = 0; region < sizeof(bases) / sizeof(*bases); region++) {
            if (!test_pte_width(bases[region], 0, ticks_per_us, use_gpt) ||
                !test_pte_width(bases[region], 1, ticks_per_us, use_gpt)) {
                set_read_latency(original, ticks_per_us, use_gpt);
                return;
            }
        }
    }
    const int restored = set_read_latency(original, ticks_per_us, use_gpt);
    reply(25, !restored, readl(DRAMC_DATLAT));
}

static void sample_tx_phase(uint32_t tap)
{
    static const uintptr_t bases[] = {UBOOT_RELOC_TEST_BASE, EXTENDED_BASE};
    uint32_t errors[2] = {0, 0};
    uint64_t mask = 0;
    const size_t words = 65536u / sizeof(uint64_t);

    for (size_t region = 0; region < 2; region++) {
        volatile uint64_t *const memory = (volatile uint64_t *)bases[region];
        for (unsigned int pass = 0; pass < PTE_TEST_PASSES; pass += 2) {
            for (size_t word = 0; word < words; word++)
                memory[word] = pte_pattern(pass, word);
            dsb_sy();
            for (size_t word = 0; word < words; word++) {
                const uint64_t diff = memory[word] ^ pte_pattern(pass, word);
                errors[region] += diff != 0;
                mask |= diff;
            }
        }
    }
    reply(26, tap, errors[0]);
    reply(27, errors[1], (uint32_t)mask);
    reply(28, (uint32_t)(mask >> 32), 0);
}

static void scan_tx_phase(void)
{
    /* The stock TX calibration writes these two fine-phase fields per PHY lane. */
    static const uint32_t registers[] = {
        0x10211e1cu, 0x10211e6cu, 0x10212e1cu, 0x10212e6cu,
    };
    uint32_t original[sizeof(registers) / sizeof(*registers)];
    unsigned int status = 0;

    for (size_t i = 0; i < sizeof(registers) / sizeof(*registers); i++)
        original[i] = readl(registers[i]);
    reply(29, original[0], original[1]);
    sample_tx_phase(64);
    for (uint32_t tap = 0; tap < 64; tap++) {
        writel(WDT_RESTART_KEY, WDT_RESTART);
        const uint32_t value = (tap << 8) | (tap << 16);

        for (size_t i = 0; i < sizeof(registers) / sizeof(*registers); i++) {
            update_register(registers[i], TX_PHASE_FIELDS, value);
            if ((readl(registers[i]) & TX_PHASE_FIELDS) != value)
                status = 1;
        }
        if (status)
            break;
        sample_tx_phase(tap);
    }
    for (size_t i = 0; i < sizeof(registers) / sizeof(*registers); i++) {
        update_register(registers[i], TX_PHASE_FIELDS, original[i] & TX_PHASE_FIELDS);
        if ((readl(registers[i]) & TX_PHASE_FIELDS) != (original[i] & TX_PHASE_FIELDS))
            status = 2;
    }
    if (!status)
        sample_tx_phase(65);
    else
        reply(26, 66, status);
    reply(30, status, 0);
}

static enum ddr_test_status run_memory_test(uintptr_t base, size_t length)
{
    struct ddr_test_failure failure = {0};
    enum ddr_test_status status = ddr_test((volatile uint32_t *)base, length, &failure);

    reply(3, status, (uint32_t)failure.byte_offset);
    reply(6, failure.expected, failure.observed);
    return status;
}

/* Each request has four bytes: lane 0 tap, lane 1 tap, DATLAT, test type.
 * Zero DATLAT keeps the table setting. 0xffffffff ends the session. */
static void train_tx_lanes(uint32_t ticks_per_us, int use_gpt)
{
    static const uint32_t registers[] = {
        0x10211e1cu, 0x10211e6cu, 0x10212e1cu, 0x10212e6cu,
    };
    static const uintptr_t bases[] = {UBOOT_RELOC_TEST_BASE, 0x46d00000u, EXTENDED_BASE};
    uint32_t original[4];
    const uint32_t latency = readl(DRAMC_DATLAT);
    uint32_t status = 0;

    for (size_t i = 0; i < 4; i++)
        original[i] = readl(registers[i]);
    reply(35, latency, ticks_per_us);
    for (;;) {
        uint8_t request[4];
        writel(WDT_RESTART_KEY, WDT_RESTART);
        usb_recv_exact(request, sizeof(request));
        if (request[3] == 255)
            break;
        if (request[0] > 63 || request[1] > 63 || request[3] > 2 ||
            (request[2] && (request[2] < 5 || request[2] > 31))) {
            status = 1;
            break;
        }
        const uint32_t fields = request[2] ? datlat_fields(request[2]) : latency & DATLAT_FIELDS;
        if ((readl(DRAMC_DATLAT) & DATLAT_FIELDS) != fields &&
            !set_read_latency(fields, ticks_per_us, use_gpt)) {
            status = 2;
            break;
        }
        for (size_t i = 0; i < 4; i++) {
            const uint32_t tap = request[i % 2];
            const uint32_t value = (tap << 8) | (tap << 16);
            update_register(registers[i], TX_PHASE_FIELDS, value);
            if ((readl(registers[i]) & TX_PHASE_FIELDS) != value)
                status = 3;
        }
        if (status || (readl(DRAMC_DATLAT) & DATLAT_FIELDS) != fields) {
            status = 3;
            break;
        }
        const uint32_t label = request[0] | (request[1] << 8) | (request[2] << 16);
        sample_tx_phase(label);
        if (request[3] == 2) {
            run_memory_test(UBOOT_RELOC_TEST_BASE, 0x10000u);
            continue;
        }
        if (!request[3])
            continue;
        run_memory_test(SCRATCH_BASE, SCRATCH_SIZE);
        writel(WDT_RESTART_KEY, WDT_RESTART);
        run_memory_test(EXTENDED_BASE, EXTENDED_SIZE);
        for (size_t i = 0; i < sizeof(bases) / sizeof(*bases); i++) {
            if (!test_pte_width(bases[i], 0, ticks_per_us, use_gpt) ||
                !test_pte_width(bases[i], 1, ticks_per_us, use_gpt))
                return;
        }
        /* Time one uncached 8 MiB write plus one verified 8 MiB read.
         * Keep the timer interval independent of USB traffic. */
        volatile uint64_t *const buffer = (volatile uint64_t *)(uintptr_t)EXTENDED_BASE;
        for (uint32_t pass = 0; pass < 3; pass++) {
            uint32_t errors = 0;
            const uint64_t seed = UINT64_C(0xa5a55a5af0f00f0f) ^ pass;
            writel(WDT_RESTART_KEY, WDT_RESTART);
            dsb_sy();
            const uint32_t start = counter(use_gpt);
            for (size_t i = 0; i < EXTENDED_SIZE / sizeof(*buffer); i++)
                buffer[i] = seed ^ ((uint64_t)i << 32) ^ i;
            dsb_sy();
            for (size_t i = 0; i < EXTENDED_SIZE / sizeof(*buffer); i++)
                errors += buffer[i] != (seed ^ ((uint64_t)i << 32) ^ i);
            dsb_sy();
            reply(36, errors, counter(use_gpt) - start);
        }
    }
    for (size_t i = 0; i < 4; i++) {
        update_register(registers[i], TX_PHASE_FIELDS, original[i] & TX_PHASE_FIELDS);
        if (readl(registers[i]) != original[i])
            status = 4;
    }
    if ((readl(DRAMC_DATLAT) & DATLAT_FIELDS) != (latency & DATLAT_FIELDS) &&
        !set_read_latency(latency, ticks_per_us, use_gpt))
        status = 4;
    if (readl(DRAMC_DATLAT) != latency)
        status = 4;
    reply(30, status, 0);
}

static void sample_memory(void)
{
    uint32_t a, b, low, high;

    /* Distinct words expose half-word truncation and adjacent-word aliasing. */
    writel(0xa5c369f0u, SCRATCH_BASE);
    writel(0x6e5a870du, SCRATCH_BASE + 4u);
    a = readl(SCRATCH_BASE);
    b = readl(SCRATCH_BASE + 4u);
    reply(7, a, b);

    writew(0x1357u, SCRATCH_BASE + 8u);
    writew(0x9bdfu, SCRATCH_BASE + 10u);
    low = readw(SCRATCH_BASE + 8u);
    high = readw(SCRATCH_BASE + 10u);
    reply(8, low | (high << 16), readl(SCRATCH_BASE + 8u));
}

static int compare_stage(uint32_t stage, uint32_t readback)
{
    reply(9, stage, readback);
    sample_memory();
    if (run_memory_test(SCRATCH_BASE, SCRATCH_SIZE) != DDR_TEST_OK)
        return 0;
    reply(10, 0, stage);
    return 1;
}

static void sync_instructions(void)
{
    __asm__ volatile("dsb sy; ic iallu; dsb sy; isb" ::: "memory");
}

static uint32_t image_crc32(const volatile uint8_t *image, uint32_t size)
{
    uint32_t crc = UINT32_MAX;

    for (uint32_t i = 0; i < size; i++) {
        crc ^= image[i];
        for (unsigned int bit = 0; bit < 8; bit++)
            crc = (crc >> 1) ^ ((crc & 1) ? 0xedb88320u : 0u);
    }
    return ~crc;
}

static void boot_uboot(uint32_t ticks_per_us, int use_gpt, int stage_fit)
{
    uint32_t (*const entry)(void) = (uint32_t (*)(void))SCRATCH_BASE;
    uint32_t header[2];
    uint32_t result;

    writel(0x5290a2c0u, SCRATCH_BASE);     /* mov w0, #0x8516 */
    writel(0xd65f03c0u, SCRATCH_BASE + 4u); /* ret */
    sync_instructions();
    result = entry();
    reply(11, result != 0x8516u, result);
    if (result != 0x8516u)
        return;

    writel(WDT_RESTART_KEY, WDT_RESTART);
    usb_recv_exact(header, sizeof(header));
    if (header[0] < 0x60u || header[0] > UBOOT_LOAD_LIMIT) {
        reply(12, 1, header[0]);
        return;
    }
    usb_recv_exact((void *)SCRATCH_BASE, header[0]);
    dsb_sy();
    result = image_crc32((volatile uint8_t *)SCRATCH_BASE, header[0]);
    reply(12, result != header[1], result);
    if (result != header[1])
        return;

    if (stage_fit) {
        writel(WDT_RESTART_KEY, WDT_RESTART);
        usb_recv_exact(header, sizeof(header));
        if (header[0] < 40u || header[0] > EXTENDED_SIZE) {
            reply(13, 1, header[0]);
            return;
        }
        usb_recv_exact((void *)EXTENDED_BASE, header[0]);
        dsb_sy();
        result = image_crc32((volatile uint8_t *)EXTENDED_BASE, header[0]);
        reply(13, result != header[1], result);
        if (result != header[1])
            return;
    }

    /* Disconnect the BootROM USB interface before U-Boot enumerates its own. */
    writeb(readb(USB_POWER_REG) & ~USB_POWER_SOFTCONN, USB_POWER_REG);
    for (unsigned int interval = 0; interval < 5; interval++) {
        /* The polling budget also gives a bounded delay if the timer stalls. */
        wait_us(30000, ticks_per_us, use_gpt);
    }
#ifdef CMCC_RECOVERY_HANDOFF
    /* A RAM recovery shell must stay up for as long as a restore takes. */
    writel(WDT_MODE_KEY, WDT_BASE);
#else
    writel((UBOOT_TIMEOUT_SECONDS << 11) | 8u, WDT_LENGTH);
    writel(WDT_RESTART_KEY, WDT_RESTART);
#endif
    sync_instructions();
    __asm__ volatile("mov x0, xzr; mov x1, xzr; mov x2, xzr; mov x3, xzr; br %0"
                     :: "r"(entry) : "x0", "x1", "x2", "x3", "memory");
    __builtin_unreachable();
}

static void run_ddr_probe(void)
{
    uint32_t command;
    uint32_t frequency;
    uint32_t pll_count = 0;
    int use_gpt = 0;
    uint64_t sctlr;
    uint64_t exception_level;

    musb_discover_eps();
    reply(0, 0, 0);
    usb_recv_exact(&command, sizeof(command));
    if (command != START_WORD)
        return;

    __asm__ volatile("mrs %0, cntfrq_el0" : "=r"(frequency));
    if (frequency == 0)
        frequency = SYS13M_HZ;
    if (frequency != SYS13M_HZ && frequency != 26000000u) {
        reply(1, 1, frequency);
        return;
    }
    if ((readl(DDRCONF0) & 0x60000000u) != 0) {
        reply(1, 2, readl(DDRCONF0));
        return;
    }
    if (!wait_us(1, frequency / 1000000u, use_gpt)) {
        use_gpt = 1;
        frequency = SYS13M_HZ;
        writel(2u, GPT2_CTRL); /* Stop and clear. */
        writel(0u, GPT2_CLK);  /* SYS13M, divide by one. */
        writel(0u, GPT2_CMP);
        writel(0x31u, GPT2_CTRL); /* Free run and enable. */
        if (!wait_us(1, frequency / 1000000u, use_gpt)) {
            reply(1, 3, readl(GPT2_CNT));
            return;
        }
    }

    size_t failed_step = configure_ddr(frequency / 1000000u, use_gpt, &pll_count);
    reply(2, failed_step != 0, failed_step ? (uint32_t)failed_step : readl(DDRCONF0));
    if (failed_step)
        return;
    reply(4, pll_count, readl(EMI_CONA));
    reply(5, readl(DRAMC_CONF1), readl(0x10211d94u));

    usb_recv_exact(&command, sizeof(command));
    if (command != TEST_WORD && command != COMPARE_WORD &&
        command != EXTENDED_WORD && command != UBOOT_WORD && command != UBOOT_FIT_WORD &&
        command != UBOOT_DDR_TEST_WORD && command != READ_LATENCY_WORD &&
        command != PTE_WIDTH_WORD && command != TX_PHASE_WORD && command != TX_LANES_WORD)
        return;
    __asm__ volatile("mrs %0, CurrentEL" : "=r"(exception_level));
    switch (exception_level >> 2) {
    case 1:
        __asm__ volatile("mrs %0, sctlr_el1" : "=r"(sctlr));
        break;
    case 2:
        __asm__ volatile("mrs %0, sctlr_el2" : "=r"(sctlr));
        break;
    case 3:
        __asm__ volatile("mrs %0, sctlr_el3" : "=r"(sctlr));
        break;
    default:
        reply(3, DDR_TEST_BAD_RANGE, (uint32_t)exception_level);
        return;
    }
    if (sctlr & 5u) {
        reply(3, DDR_TEST_BAD_RANGE, (uint32_t)sctlr);
        return;
    }

    if (command == READ_LATENCY_WORD) {
        scan_read_latency(frequency / 1000000u, use_gpt);
        return;
    }
    if (command == PTE_WIDTH_WORD) {
        compare_pte_width(frequency / 1000000u, use_gpt);
        return;
    }
    if (command == TX_LANES_WORD) {
        train_tx_lanes(frequency / 1000000u, use_gpt);
        return;
    }
    if (command == TX_PHASE_WORD) {
        scan_tx_phase();
        return;
    }
    if (command == UBOOT_DDR_TEST_WORD) {
        if (run_memory_test(UBOOT_STACK_TEST_BASE, UBOOT_STACK_TEST_SIZE) == DDR_TEST_OK) {
            writel(WDT_RESTART_KEY, WDT_RESTART);
            run_memory_test(UBOOT_RELOC_TEST_BASE, UBOOT_RELOC_TEST_SIZE);
        }
        return;
    }

    if (command != COMPARE_WORD) {
        if (run_memory_test(SCRATCH_BASE, SCRATCH_SIZE) != DDR_TEST_OK || command == TEST_WORD)
            return;
        writel(WDT_RESTART_KEY, WDT_RESTART);
        if (run_memory_test(EXTENDED_BASE, EXTENDED_SIZE) == DDR_TEST_OK &&
            (command == UBOOT_WORD || command == UBOOT_FIT_WORD))
            boot_uboot(frequency / 1000000u, use_gpt, command == UBOOT_FIT_WORD);
        return;
    }

    if (compare_stage(0, 0))
        return;
    apply_registers(stock_rx_gating, sizeof(stock_rx_gating) / sizeof(stock_rx_gating[0]));
    if (compare_stage(1, readl(0x10207a04u)))
        return;
    apply_registers(stock_dq_delays, sizeof(stock_dq_delays) / sizeof(stock_dq_delays[0]));
    if (compare_stage(2, readl(0x10211e6cu)))
        return;

    /* Repeat the original drive calibration result in its 10-bit fields. */
    const uint32_t drive = (STOCK_DRIVE_P << 5) | STOCK_DRIVE_N;
    update_register(DRAMC_DRV_A8, 0x000ffc00u, drive << 10);
    update_register(DRAMC_DRV_AC, 0x3fffffffu, (drive << 20) | (drive << 10) | drive);
    if (compare_stage(3, readl(DRAMC_DRV_AC)))
        return;

    /* Evaluate the remaining CONF1 bit difference separately from drive strength. */
    update_register(DRAMC_CONF1, 2u, 2u);
    if (!compare_stage(4, readl(DRAMC_CONF1)))
        reply(10, 1, 4);
}

void reader_main(void)
{
    /* SYS32K supplies 64 timeout counts per second, at bits 15:5. */
    writel((WDT_TIMEOUT_SECONDS << 11) | 8u, WDT_LENGTH);
    writel(WDT_RESTART_KEY, WDT_RESTART);
    writel(WDT_MODE_KEY | WDT_MODE_EN | WDT_MODE_EXT, WDT_BASE);

    run_ddr_probe();

    /* Start the stock boot chain after the last USB packet was delivered. */
    writel(WDT_RESTART_KEY, WDT_RESTART);
    writel(WDT_SWRST_KEY, WDT_SWRST);
}
