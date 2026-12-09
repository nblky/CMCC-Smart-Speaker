// SPDX-License-Identifier: GPL-2.0-or-later
#include <stddef.h>
#include <stdint.h>
#include "LzmaDec.h"
#include "stage-size.h"

#ifdef CMCC_USB_REHEARSAL
#define reader_main unused_nand_reader
#include "nand_reader.c"
#undef reader_main
#else
static inline uint32_t readl(uintptr_t addr)
{
    uint32_t value = *(volatile uint32_t *)addr;
    __asm__ volatile("dsb sy" ::: "memory");
    return value;
}

static inline void writel(uint32_t value, uintptr_t addr)
{
    *(volatile uint32_t *)addr = value;
    __asm__ volatile("dsb sy" ::: "memory");
}
#endif

#include "ddr-init.h"

#define UBOOT_ENTRY 0x40080000u
#define LZMA_WORK   0x40200000u
#define WDT_MODE    0x10007000u
#define WDT_LENGTH_REG 0x10007004u
#define WDT_RELOAD  0x10007008u
#define WDT_RESET   0x10007014u
#define WDT_KEY     0x22000000u

extern const uint8_t compressed_start[];
#ifndef CMCC_USB_REHEARSAL
void prepare_usb_stage(unsigned stage);
#else
static inline void prepare_usb_stage(unsigned stage) { (void)stage; }
#endif

void *memcpy(void *dest, const void *src, size_t size)
{
    uint8_t *out = dest;
    const uint8_t *in = src;
    for (size_t i = 0; i < size; i++)
        out[i] = in[i];
    return dest;
}

/* LzmaDecode uses the output buffer as the dictionary and allocates only
 * the probability table. The single allocation is bounded in trained DDR. */
static void *alloc_probs(void *context, size_t size)
{
    (void)context;
    return size <= 0x10000 ? (void *)LZMA_WORK : NULL;
}

static void free_probs(void *context, void *pointer)
{
    (void)context;
    (void)pointer;
}

static int unpack(const uint8_t *input)
{
    ISzAlloc allocator = {alloc_probs, free_probs};
    SizeT size = UBOOT_SIZE, packed = PACKED_SIZE - LZMA_PROPS_SIZE;
    ELzmaStatus status;
    uint8_t *out = (uint8_t *)UBOOT_ENTRY;
    int err = LzmaDecode(out, &size, input + LZMA_PROPS_SIZE, &packed,
                         input, LZMA_PROPS_SIZE, LZMA_FINISH_END, &status, &allocator);
    if (err || status != LZMA_STATUS_FINISHED_WITH_MARK || size != UBOOT_SIZE ||
        packed != PACKED_SIZE - LZMA_PROPS_SIZE)
        return 0;

#if UBOOT_BRANCH_FILTER
    /* Undo the position filter before checking and executing the image. */
    uint32_t *words = (uint32_t *)out;
    for (uint32_t i = 0; i < size / sizeof(*words); i++) {
        uint32_t word = words[i];

        if ((word & 0xfc000000u) == 0x94000000u)
            words[i] = 0x94000000u | ((word - i) & 0x03ffffffu);
    }
#endif

    uint32_t crc = UINT32_MAX;
    for (size_t i = 0; i < size; i++)
        __asm__("crc32b %w0,%w0,%w1" : "+r"(crc) : "r"((unsigned)out[i]));
    return ~crc == UBOOT_CRC;
}

void cold_main(void)
{
    unsigned freq, pll_count = 0;
    int gpt = 0;
    const uint8_t *input = compressed_start;

    prepare_usb_stage(1);
    writel((30u << 11) | 8u, WDT_LENGTH_REG);
    writel(0x1971u, WDT_RELOAD);
    writel(WDT_KEY | 5u, WDT_MODE);
    __asm__ volatile("mrs %0, cntfrq_el0" : "=r"(freq));
    if (freq == 0)
        freq = SYS13M_HZ;
    if ((freq != SYS13M_HZ && freq != 26000000u) || (readl(DDRCONF0) & 0x60000000u))
        goto fail;
    if (!wait_us(1, freq / 1000000u, 0)) {
        gpt = 1;
        freq = SYS13M_HZ;
        writel(2, GPT2_CTRL);
        writel(0, GPT2_CLK);
        writel(0, GPT2_CMP);
        writel(0x31, GPT2_CTRL);
        if (!wait_us(1, freq / 1000000u, gpt))
            goto fail;
    }
    if (configure_ddr(freq / 1000000u, gpt, &pll_count))
        goto fail;
    prepare_usb_stage(2);

#ifdef CMCC_USB_REHEARSAL
    /* BootROM USB downloads the small code prefix. Its test transport supplies
     * exactly the stream that NAND BootROM places after the production SPL. */
    musb_discover_eps();
    usb_send("DDR1", 4);
    input = (const uint8_t *)0x40800000u;
    usb_recv_exact((void *)input, PACKED_SIZE);
    usb_send("RX01", 4);
    writel(0x1971u, WDT_RELOAD);
#endif
    if (!unpack(input)) {
#ifdef CMCC_USB_REHEARSAL
        usb_send("BAD1", 4);
#endif
        goto fail;
    }
#ifdef CMCC_USB_REHEARSAL
    usb_send("CRC1", 4);
    writeb(readb(MUSB_BASE + 1) & ~(1u << 6), MUSB_BASE + 1);
    for (unsigned i = 0; i < 5; i++)
        wait_us(30000, freq / 1000000u, gpt);
#endif
    prepare_usb_stage(3);
    /* Linux runs without the probe's reset deadline. */
    writel(WDT_KEY, WDT_MODE);
    __asm__ volatile("dsb sy; ic iallu; dsb sy; isb; mov x0,xzr; mov x1,xzr; "
                     "mov x2,xzr; mov x3,xzr; br %0" :: "r"((uintptr_t)UBOOT_ENTRY)
                     : "x0", "x1", "x2", "x3", "memory");
    __builtin_unreachable();
fail:
    writel(0x1209, WDT_RESET);
}
