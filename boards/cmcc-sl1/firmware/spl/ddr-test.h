#ifndef CMCC_SL1_DDR_TEST_H
#define CMCC_SL1_DDR_TEST_H

#include <stddef.h>
#include <stdint.h>

enum ddr_test_status {
    DDR_TEST_OK,
    DDR_TEST_BAD_RANGE,
    DDR_TEST_DATA,
    DDR_TEST_ADDRESS,
    DDR_TEST_PATTERN,
};

struct ddr_test_failure {
    size_t byte_offset;
    uint32_t expected;
    uint32_t observed;
};

/*
 * The caller supplies initialized, exclusively owned DDR scratch space.
 * The test overwrites it. Use an uncached mapping for physical DDR validation.
 * The length must be a power of two and at least 8 bytes. The base must be
 * aligned to the length so the sparse probes exercise individual address bits.
 */
enum ddr_test_status ddr_test(volatile uint32_t *base, size_t length,
                              struct ddr_test_failure *failure);

#endif
