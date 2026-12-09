#include "ddr-test.h"

/* QEMU virt starts at _start with its MMU and caches off. */
__asm__(".section .text.start,\"ax\"\n"
        ".global _start\n"
        "_start:\n"
        "msr daifset, #0xf\n"
        "ldr x0, =0x40210000\n"
        "mov sp, x0\n"
        "bl qemu_main\n"
        "1: wfe\n"
        "b 1b\n"
        ".text\n");

static void semihost(uintptr_t operation, const void *argument)
{
    register uintptr_t x0 __asm__("x0") = operation;
    register const void *x1 __asm__("x1") = argument;

    __asm__ volatile("hlt #0xf000" : "+r"(x0) : "r"(x1) : "memory");
}

void qemu_main(void)
{
    volatile uint32_t *const base = (volatile uint32_t *)0x40080000;
    const size_t length = 0x80000;
    struct ddr_test_failure failure;
    enum ddr_test_status status;

    status = ddr_test(base + 1, length, &failure);
    if (status != DDR_TEST_BAD_RANGE) {
        const uintptr_t exit_args[] = {0x20026, 1};

        semihost(4, "DDR_TEST_FAILED accepted misaligned scratch region\n");
        semihost(0x20, exit_args);
        return;
    }

    status = ddr_test(base, length, &failure);
    semihost(4, status == DDR_TEST_OK ? "DDR_TEST_OK 512 KiB\n" : "DDR_TEST_FAILED 512 KiB\n");
    if (status == DDR_TEST_OK) {
        status = ddr_test((volatile uint32_t *)0x40800000, 0x00800000, &failure);
        semihost(4, status == DDR_TEST_OK ? "DDR_TEST_OK 8 MiB\n" : "DDR_TEST_FAILED 8 MiB\n");
    }
    const uintptr_t exit_args[] = {0x20026, status};

    semihost(0x20, exit_args);
}
