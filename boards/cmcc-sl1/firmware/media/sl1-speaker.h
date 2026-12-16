// SPDX-License-Identifier: GPL-2.0-only
#pragma once
#include <stdint.h>
#include <stdio.h>
#include <string.h>
#include <math.h>
#include "../voice/sl1-volume.h"
#include "sl1-stock-peq.h"
#include "sl1-peq-range.h"

struct biquad { double b0,b1,b2,f1,f2; };
struct speaker {
    struct biquad bands[11];
    double history[2][11][2];
    double gain, target, increment;
    double wet;
    int eq_enabled;
    int remaining, trim[3], peq[6], level, refresh;
};

/* Only these six slots have a defined centre frequency in the SL1 table. */
static const int sl1_peq_slots[] = {0, 1, 3, 4, 5, 6};

static inline struct biquad speaker_peq(int slot, double offset_db)
{
    const int32_t *c = sl1_stock_peq[slot];
    struct biquad stock = {ldexp(c[0],-27), ldexp(c[1],-27), ldexp(c[2],-27),
                           ldexp(c[3],-28), ldexp(c[4],-28)};
    if (!offset_db) return stock;

    /* Invert the normalized peaking filter. Keep cos(w0) and alpha = sin(w0)/(2Q)
     * from the factory coefficients; change only the gain A = 10^(dB/40). */
    double cos_w = stock.f1 / (1 - stock.f2);
    double factory_a = sqrt((stock.b0 - stock.b2) / (1 + stock.f2));
    double alpha = factory_a * (1 + stock.f2) / (1 - stock.f2);
    double a = factory_a * pow(10.0, offset_db / 40.0);
    double a0 = 1 + alpha / a;
    return (struct biquad){(1 + alpha*a)/a0, -2*cos_w/a0, (1 - alpha*a)/a0,
                           2*cos_w/a0, -(1 - alpha/a)/a0};
}

static inline void speaker_init(struct speaker *s)
{
    memset(s, 0, sizeof(*s));
    s->level = -1;
    s->eq_enabled = 1;
    s->wet = 1;
    for (int i = 0; i < 8; ++i) {
        s->bands[i] = speaker_peq(i, 0);
    }
    for (int i = 8; i < 11; ++i) s->bands[i].b0 = 1;
}

/* Retain the sound of saved settings from the earlier three-tone UI. */
static inline struct biquad speaker_trim(int band, int db)
{
    if (!db) return (struct biquad){.b0=1};
    const double hz[] = {120,800,6000};
    double a=pow(10, db/40.0), w=2*M_PI*hz[band]/44100, c=cos(w), alpha=sin(w)/sqrt(2.0);
    double b0,b1,b2,a0,a1,a2;
    if (band == 1) {
        b0=1+alpha*a; b1=-2*c; b2=1-alpha*a;
        a0=1+alpha/a; a1=b1; a2=1-alpha/a;
    } else {
        double sign=band == 0 ? 1 : -1;
        double p=a+1, m=a-1, t=2*sqrt(a)*alpha;
        b0=a*(p-sign*m*c+t); b1=2*a*(sign*m-p*c); b2=a*(p-sign*m*c-t);
        a0=p+sign*m*c+t; a1=-2*(sign*m+p*c); a2=p+sign*m*c-t;
    }
    return (struct biquad){b0/a0,b1/a0,b2/a0,-a1/a0,-a2/a0};
}

static inline void speaker_update(struct speaker *s, unsigned frames)
{
    s->refresh -= (int)frames;
    if (s->refresh > 0) return;
    s->refresh = 1024;
    FILE *f=fopen("/run/cmcc-speaker.state","r");
    if (!f) return;
    int level, trim[3], peq[6] = {0}, enabled = 1, version = 1;
    int count = fscanf(f, "%d%d%d%d%d%d%d%d%d%d%d%d", &level, &trim[0], &trim[1], &trim[2],
                       &peq[0], &peq[1], &peq[2], &peq[3], &peq[4], &peq[5], &enabled, &version);
    fclose(f);
    if ((count != 4 && count != 10 && count != 11 && count != 12) || level < 0 || level > 100 ||
        (enabled != 0 && enabled != 1)) return;
    if (count == 12 && version != 2) return;
    for (int i = 0; i < 6; ++i) {
        if (version == 1) {
            if (peq[i] < -6 || peq[i] > 6) return;
            peq[i] = sl1_limit_eq_offset(i, peq[i] * 2);
        } else if (sl1_limit_eq_offset(i, peq[i]) != peq[i]) return;
    }
    if (s->level < 0) s->wet = enabled;
    s->eq_enabled = enabled;
    for (int i=0; i<6; ++i) {
        if (s->peq[i] != peq[i]) {
            int slot = sl1_peq_slots[i];
            s->bands[slot] = speaker_peq(slot, 0.5 * peq[i]);
            s->peq[i] = peq[i];
        }
    }
    for (int i=0;i<3;i++) {
        if (trim[i]<-6 || trim[i]>6) return;
        if (s->trim[i]!=trim[i]) {
            s->bands[i+8]=speaker_trim(i,trim[i]);
            s->trim[i]=trim[i];
        }
    }
    if (level!=s->level) {
        s->level=level;
        s->target=level ? pow(10,sl1_media_db(level)/20) : 0;
        s->remaining=441;
        s->increment=(s->target-s->gain)/s->remaining;
    }
}

static inline void speaker_frame(struct speaker *s)
{
    /* Crossfade over 10 ms when bypassing the EQ during playback. */
    if (s->wet < s->eq_enabled) s->wet = fmin(1, s->wet + 1.0/441);
    else if (s->wet > s->eq_enabled) s->wet = fmax(0, s->wet - 1.0/441);
    if (s->remaining && --s->remaining) s->gain+=s->increment;
    else s->gain=s->target;
}

static inline double speaker_sample(struct speaker *s, unsigned channel, double x)
{
    double dry = x;
    for (int i=0;i<11;i++) {
        struct biquad *b=&s->bands[i];
        double *h=s->history[channel][i];
        double y=b->b0*x+h[0];
        h[0]=b->b1*x+b->f1*y+h[1];
        h[1]=b->b2*x+b->f2*y;
        x=y;
    }
    return (dry + s->wet * (x - dry)) * s->gain;
}
