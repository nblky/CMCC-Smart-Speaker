// SPDX-License-Identifier: GPL-2.0-only
#pragma once
/* Factory centre gains in half-dB units, ordered by active PPC slot. */
static const int sl1_factory_half_db[] = {-10, -12, -26, -8, -8, 3};

enum { SL1_EQ_MAX_HALF_DB = 40 };

static inline int sl1_limit_eq_offset(int band, long offset)
{
    int base = sl1_factory_half_db[band];
    if (offset > SL1_EQ_MAX_HALF_DB - base) return SL1_EQ_MAX_HALF_DB - base;
    if (offset < -SL1_EQ_MAX_HALF_DB - base) return -SL1_EQ_MAX_HALF_DB - base;
    return offset;
}
