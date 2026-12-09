#include "ddr-test.h"

static int check_word(volatile const uint32_t *base, size_t word,
                      uint32_t expected, struct ddr_test_failure *failure)
{
    uint32_t observed = base[word];

    if (observed == expected)
        return 1;

    failure->byte_offset = word * sizeof(*base);
    failure->expected = expected;
    failure->observed = observed;
    return 0;
}

enum ddr_test_status ddr_test(volatile uint32_t *base, size_t length,
                              struct ddr_test_failure *failure)
{
    size_t words;
    size_t word;
    unsigned int bit;
    unsigned int pass;
    uint32_t value;
    uint32_t pattern = UINT32_C(0xaaaaaaaa);

    if (!base || !failure || length < 2 * sizeof(*base) ||
        (length & (length - 1)) != 0 ||
        ((uintptr_t)base & (length - 1)) != 0)
        return DDR_TEST_BAD_RANGE;
    words = length / sizeof(*base);

    for (bit = 0; bit < 32; bit++) {
        value = UINT32_C(1) << bit;
        base[0] = value;
        __sync_synchronize();
        if (!check_word(base, 0, value, failure))
            return DDR_TEST_DATA;
        base[0] = ~value;
        __sync_synchronize();
        if (!check_word(base, 0, ~value, failure))
            return DDR_TEST_DATA;
    }

    base[0] = pattern;
    for (word = 1; word < words; word <<= 1)
        base[word] = ~pattern;
    __sync_synchronize();
    if (!check_word(base, 0, pattern, failure))
        return DDR_TEST_ADDRESS;

    for (word = 1; word < words; word <<= 1) {
        size_t probe;

        base[word] = pattern;
        __sync_synchronize();
        for (probe = 1; probe < words; probe <<= 1) {
            if (probe != word && !check_word(base, probe, ~pattern, failure))
                return DDR_TEST_ADDRESS;
        }
        base[word] = ~pattern;
    }

    for (pass = 0; pass < 2; pass++) {
        for (word = 0; word < words; word++)
            base[word] = pattern ^ (uint32_t)word;
        __sync_synchronize();
        for (word = 0; word < words; word++) {
            if (!check_word(base, word, pattern ^ (uint32_t)word, failure))
                return DDR_TEST_PATTERN;
        }
        pattern = ~pattern;
    }
    return DDR_TEST_OK;
}
