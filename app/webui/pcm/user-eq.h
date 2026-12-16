// SPDX-License-Identifier: GPL-2.0-only
#pragma once
#include <math.h>
#include <stdio.h>
#include <string.h>
#include <sys/stat.h>

#define CMCC_EQ_STATE "/run/cmcc-user-eq"
struct eq_section { double b0,b1,b2,a1,a2, history[2][2]; };
struct eq_bank { int count; double gain, boost_ceiling; struct eq_section bands[10]; };
struct user_eq {
    struct eq_bank current, previous;
    struct timespec modified;
    ino_t inode;
    int rate, poll, fade;
};

static inline void eq_init(struct user_eq *eq, int rate)
{
    memset(eq, 0, sizeof(*eq));
    eq->rate = rate;
    eq->current.gain = 1;
}

static inline void eq_update(struct user_eq *eq, int frames)
{
    eq->poll -= frames;
    if (eq->poll > 0 || eq->fade) return;
    eq->poll = eq->rate / 10;
    struct stat st;
    if (stat(CMCC_EQ_STATE, &st) ||
        (st.st_ino == eq->inode && st.st_mtim.tv_sec == eq->modified.tv_sec &&
         st.st_mtim.tv_nsec == eq->modified.tv_nsec)) return;

    FILE *f = fopen(CMCC_EQ_STATE, "r");
    if (!f) return;
    struct eq_bank next = {0};
    int rate;
    int ok = !fstat(fileno(f), &st) &&
        fscanf(f, "%d%d%lf", &rate, &next.count, &next.gain) == 3 &&
        rate == eq->rate && next.count >= 0 && next.count <= 10 &&
        next.gain > 0 && next.gain <= 1;
    for (int i = 0; ok && i < next.count; ++i) {
        struct eq_section *b = &next.bands[i];
        ok = fscanf(f, "%lf%lf%lf%lf%lf", &b->b0,&b->b1,&b->b2,&b->a1,&b->a2) == 5;
    }
    // Optional last line is the post-EQ soft limiter ceiling, including
    // the user's maximum attenuation. No boost preserves exact bypass.
    double ceiling;
    if (ok && fscanf(f, "%lf", &ceiling) == 1 && ceiling > 0 && ceiling <= 1)
        next.boost_ceiling = ceiling * 32767;
    fclose(f);
    if (!ok) return;
    eq->previous = eq->current;
    eq->current = next;
    eq->fade = eq->inode ? eq->rate / 50 : 0;
    eq->modified = st.st_mtim;
    eq->inode = st.st_ino;
}

static inline double eq_filter(struct eq_bank *bank, int channel, double x)
{
    x *= bank->gain;
    for (int i = 0; i < bank->count; ++i) {
        struct eq_section *b = &bank->bands[i];
        double *h = b->history[channel];
        double y = b->b0*x + h[0];
        h[0] = b->b1*x - b->a1*y + h[1];
        h[1] = b->b2*x - b->a2*y;
        x = y;
    }
    if (bank->boost_ceiling > 0) {
        // +3 dB for quiet material, smoothly compress approaching full scale.
        double magnitude = fabs(x) * 1.4125375 / bank->boost_ceiling;
        if (magnitude > 0.5) magnitude = 1.0 - 0.25 / magnitude;
        x = copysign(magnitude * bank->boost_ceiling, x);
    }
    return x;
}

static inline double eq_sample(struct user_eq *eq, int channel, double x)
{
    double y = eq_filter(&eq->current, channel, x);
    if (eq->fade > 0) {
        double old = eq_filter(&eq->previous, channel, x);
        y += (old - y) * eq->fade / (eq->rate / 50);
        if (channel == 1) --eq->fade;
    }
    return y;
}
