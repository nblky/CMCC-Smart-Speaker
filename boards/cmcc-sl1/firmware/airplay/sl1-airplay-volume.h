/* SPDX-License-Identifier: GPL-2.0-only */
#include <math.h>
#include "sl1-volume.h"

/* Shairport mixer levels are hundredths of a dB. The caller handles mute. */
static inline double sl1_factory_attenuation(double airplay, int max_db, int min_db) {
    int percent = sl1_airplay_percent(airplay);
    if (!percent) return min_db;
    return fmax(min_db, fmin(max_db, 100.0 * sl1_media_db(percent)));
}
