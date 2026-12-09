// SPDX-License-Identifier: GPL-2.0-only
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#include "sherpa-onnx/c-api/c-api.h"

enum { RATE = 16000, FRAME = RATE / 50, REFRACTORY_FRAMES = 60 };

int main(int argc, char **argv)
{
    if (argc != 6) {
        fprintf(stderr, "usage: sl1-kws ENCODER DECODER JOINER TOKENS KEYWORDS < mono.s16\n");
        return 2;
    }
    SherpaOnnxKeywordSpotterConfig config = {0};
    config.feat_config.sample_rate = RATE;
    config.feat_config.feature_dim = 80;
    config.model_config.transducer.encoder = argv[1];
    config.model_config.transducer.decoder = argv[2];
    config.model_config.transducer.joiner = argv[3];
    config.model_config.tokens = argv[4];
    const char *provider = getenv("SL1_KWS_PROVIDER");
    config.model_config.provider = provider ? provider : "cpu";
    config.model_config.num_threads = 1;
    config.max_active_paths = 8;
    config.num_trailing_blanks = 2;
    config.keywords_score = 2.95f;
    config.keywords_threshold = 0.25f;
    config.keywords_file = argv[5];

    const SherpaOnnxKeywordSpotter *spotter = SherpaOnnxCreateKeywordSpotter(&config);
    if (!spotter)
        return 1;
    const SherpaOnnxOnlineStream *stream = SherpaOnnxCreateKeywordStream(spotter);
    if (!stream) {
        SherpaOnnxDestroyKeywordSpotter(spotter);
        return 1;
    }
    fputs("SL1 KWS ready\n", stderr);
    int16_t pcm[FRAME];
    float waveform[FRAME];
    int cooldown = 0;
    size_t samples;
    while ((samples = fread(pcm, sizeof(*pcm), FRAME, stdin))) {
        if (cooldown) {
            --cooldown;
            continue;
        }
        for (size_t i = 0; i < samples; ++i)
            waveform[i] = pcm[i] / 32768.0f;
        SherpaOnnxOnlineStreamAcceptWaveform(stream, RATE, waveform, samples);
        while (SherpaOnnxIsKeywordStreamReady(spotter, stream)) {
            SherpaOnnxDecodeKeywordStream(spotter, stream);
            const SherpaOnnxKeywordResult *result = SherpaOnnxGetKeywordResult(spotter, stream);
            const int matched = result && result->keyword && result->keyword[0];
            // Competing pronunciations use the other- prefix. Other entries can wake the panel.
            const int woke = matched && strncmp(result->keyword, "other-", sizeof("other-") - 1) != 0;
            if (woke)
                fprintf(stderr, "SL1 KWS matched %s\n", result->keyword);
            if (result)
                SherpaOnnxDestroyKeywordResult(result);
            if (woke) {
                // -1 denotes unavailable direction, beam and score for this backend.
                puts("WAKE -1 -1 -1");
                fflush(stdout);
                cooldown = REFRACTORY_FRAMES;
            }
            if (matched) {
                SherpaOnnxResetKeywordStream(spotter, stream);
                break;
            }
        }
    }
    SherpaOnnxDestroyOnlineStream(stream);
    SherpaOnnxDestroyKeywordSpotter(spotter);
    return ferror(stdin) || ferror(stdout);
}
