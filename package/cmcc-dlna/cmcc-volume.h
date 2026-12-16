// SPDX-License-Identifier: GPL-2.0-only
#pragma once
#include <math.h>

enum { PHONE_STEPS = 15, VOLUME_LEVELS = 101 };
static inline double cmcc_media_db(int percent)
{
    return percent <= 50 ? -60.0 + 0.8 * percent : -20.0 + 0.4 * (percent - 50);
}
/* AirPlay encodes slider position across -30..0, with -144 for mute. */
static inline int cmcc_airplay_percent(double volume)
{
    if (!(volume > -30.0 && volume <= 0.0)) return 0;
    int percent = (int)lround((volume + 30.0) * (100.0 / 30.0));
    return percent ? percent : 1;
}
static inline double cmcc_airplay_volume(int percent)
{
    return percent ? -30.0 + 0.3 * percent : -144.0;
}
static inline int cmcc_step_percent(int step)
{
    return (step * 100 + PHONE_STEPS / 2) / PHONE_STEPS;
}
static inline int cmcc_phone_percent(int value, int maximum)
{
    int step = (value * PHONE_STEPS + maximum / 2) / maximum;
    return value && !step ? cmcc_step_percent(1) : cmcc_step_percent(step);
}
static inline int cmcc_next_percent(int current, int direction)
{
    /* Factory dingdong VolumeController amplitudes (% of full scale):
     * 1, 2, 4, 8, 16, 24, 30, 40, 52, 68, 75, 100.
     * Each position below is nearest in dB on the cmcc_media_db() curve. */
    static const int key_percent[] = {25, 33, 40, 48, 60, 69, 74, 80, 86, 92, 94, 100};
    int previous = 0;
    for (unsigned i = 0; i < sizeof(key_percent) / sizeof(key_percent[0]); ++i) {
        if (direction > 0 && key_percent[i] > current) return key_percent[i];
        if (direction < 0 && key_percent[i] >= current) return previous;
        previous = key_percent[i];
    }
    return previous;
}
enum stream_action { STREAM_LEVEL, STREAM_TICK, STREAM_PAUSE, STREAM_SEEK };
struct stream_event { int action, value; };
