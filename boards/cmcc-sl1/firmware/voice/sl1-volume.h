// SPDX-License-Identifier: GPL-2.0-only
#pragma once
#include <math.h>

enum { PHONE_STEPS = 15, VOLUME_LEVELS = 101 };
static inline double sl1_media_db(int percent)
{
    return percent <= 50 ? -60.0 + 0.8 * percent : -20.0 + 0.4 * (percent - 50);
}
/* AirPlay encodes slider position across -30..0, with -144 for mute. */
static inline int sl1_airplay_percent(double volume)
{
    if (!(volume > -30.0 && volume <= 0.0)) return 0;
    int percent = (int)lround((volume + 30.0) * (100.0 / 30.0));
    return percent ? percent : 1;
}
static inline double sl1_airplay_volume(int percent)
{
    return percent ? -30.0 + 0.3 * percent : -144.0;
}
static inline int sl1_step_percent(int step)
{
    return (step * 100 + PHONE_STEPS / 2) / PHONE_STEPS;
}
static inline int sl1_phone_percent(int value, int maximum)
{
    int step = (value * PHONE_STEPS + maximum / 2) / maximum;
    return value && !step ? sl1_step_percent(1) : sl1_step_percent(step);
}
/* Factory key amplitudes mapped to the nearest percentage on sl1_media_db(). */
static const int sl1_key_percent[] = {0, 25, 33, 40, 48, 60, 69, 74, 80, 86, 92, 94, 100};
static inline int sl1_next_key_level(int current, int direction)
{
    const int last = sizeof(sl1_key_percent) / sizeof(sl1_key_percent[0]) - 1;
    for (int i = 1; i <= last; ++i) {
        if (direction > 0 && sl1_key_percent[i] > current) return i;
        if (direction < 0 && sl1_key_percent[i] >= current) return i - 1;
    }
    return last;
}
enum stream_action { STREAM_LEVEL, STREAM_TICK, STREAM_PAUSE, STREAM_SEEK };
struct stream_event { int action, value; };
