// SPDX-License-Identifier: GPL-2.0-only
#include <stdint.h>
#include <stdio.h>

extern int voice_trigger_init(void);
extern int voice_trigger_feed(const int16_t *, int);
extern void voice_trigger_uninit(void);

int main(void)
{
    int16_t input[1024][4], mono[1024];
    if (voice_trigger_init() != 0)
        return 1;
    setvbuf(stdout, NULL, _IOLBF, 0);
    puts("ready");
    unsigned frames = 0;
    uint64_t power[4] = {0};
    while (fread(input, sizeof(input[0]), 1024, stdin) == 1024) {
        for (size_t i = 0; i < 1024; i++) {
            int32_t sum = 0;
            for (size_t ch = 0; ch < 4; ch++) {
                int32_t sample = input[i][ch];
                sum += sample;
                power[ch] += (uint32_t)(sample * sample);
            }
            mono[i] = sum / 4;
        }
        if (voice_trigger_feed(mono, 1024) == 0)
            puts("wake");
        if (++frames == 8) {
            printf("power %u %u %u %u\n", (unsigned)(power[0] / 8192),
                   (unsigned)(power[1] / 8192), (unsigned)(power[2] / 8192),
                   (unsigned)(power[3] / 8192));
            for (size_t ch = 0; ch < 4; ch++)
                power[ch] = 0;
            frames = 0;
        }
    }
    voice_trigger_uninit();
    return ferror(stdin) != 0;
}
