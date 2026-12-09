// SPDX-License-Identifier: GPL-2.0-only
/* Raw SL1 capture: six microphones followed by two synchronous speaker references. */
#include <speex/speex_echo.h>
#include <stdint.h>
#include <stdio.h>
#include <string.h>

enum { MICS = 6, CHANNELS = 8, FRAME = 160, RATE = 16000 };
enum { REF_RMS_MIN = 32, REF_RELEASE_FRAMES = 15 };
int main(int argc, char **argv)
{
    const int mono = argc == 2 && !strcmp(argv[1], "--mono");
    if (argc != 1 && !mono) {
        fputs("usage: sl1-aec [--mono] < eight-channel.s16\n", stderr);
        return 2;
    }
    const size_t output_channels = mono ? 1 : MICS;
    int rate = RATE;
    SpeexEchoState *echo = speex_echo_state_init_mc(FRAME, RATE / 8, output_channels, 1);
    if (!echo) return 1;
    speex_echo_ctl(echo, SPEEX_ECHO_SET_SAMPLING_RATE, &rate);
    int16_t input[FRAME][CHANNELS], mics[FRAME * MICS], ref[FRAME], clean[FRAME * MICS];
    size_t samples;
    int status = 0, ref_hold = 0, previous_gate = 0;
    while ((samples = fread(input, sizeof(int16_t), FRAME * CHANNELS, stdin))) {
        if (samples % CHANNELS) { status = 1; break; }
        size_t frames = samples / CHANNELS;
        int64_t reference_energy = 0, reference_sum = 0;
        for (size_t i = 0; i < FRAME; ++i) {
            for (size_t j = 0; j < output_channels; ++j)
                mics[i * output_channels + j] = i < frames ? input[i][j] : 0;
            /* The board has a single speaker. Both ADC reference slots see the mix. */
            ref[i] = i < frames ? ((int)input[i][6] + input[i][7]) / 2 : 0;
            reference_energy += (int)ref[i] * ref[i];
            reference_sum += ref[i];
        }
        const int64_t threshold = (int64_t)frames * REF_RMS_MIN;
        // DC offset in the ADC does not count as speaker activity.
        if ((int64_t)frames * reference_energy - reference_sum * reference_sum >= threshold * threshold)
            ref_hold = REF_RELEASE_FRAMES;
        const int gate = ref_hold > 0;
        const int16_t *output = mics;
        if (!mono || gate || previous_gate) {
            speex_echo_cancellation(echo, mics, ref, clean);
            if (mono && gate != previous_gate) {
                // Crossfade one block when the playback reference starts or stops.
                for (size_t i = 0; i < frames; ++i) {
                    const int step = (int)i + 1;
                    const int weight = gate * step + previous_gate * (FRAME - step);
                    clean[i] = (weight * clean[i] + (FRAME - weight) * mics[i]) / FRAME;
                }
            }
            output = clean;
        }
        if (ref_hold) --ref_hold;
        previous_gate = gate;
        if (fwrite(output, output_channels * sizeof(*output), frames, stdout) != frames || fflush(stdout)) {
            status = 1;
            break;
        }
    }
    speex_echo_state_destroy(echo);
    return status || ferror(stdin) || ferror(stdout);
}
