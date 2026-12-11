// SPDX-License-Identifier: GPL-2.0-only
#include <stdint.h>
#include <stdio.h>

extern int voice_trigger_init(void);
extern int voice_trigger_feed(const int16_t *, int);
extern void voice_trigger_uninit(void);

int main(void)
{
    int16_t mono[1024];
    if (voice_trigger_init() != 0)
        return 1;
    setvbuf(stdout, NULL, _IOLBF, 0);
    puts("ready");
    while (fread(mono, sizeof(mono[0]), 1024, stdin) == 1024) {
        if (voice_trigger_feed(mono, 1024) == 0)
            puts("wake");
        puts("frame");
    }
    voice_trigger_uninit();
    return ferror(stdin) != 0;
}
