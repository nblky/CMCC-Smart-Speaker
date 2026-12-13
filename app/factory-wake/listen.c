// SPDX-License-Identifier: GPL-2.0-only
#include <errno.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/socket.h>
#include <unistd.h>

#define FRAME_SAMPLES 256

#ifndef MODEL_DIR
#define MODEL_DIR "/opt/cmcc-factory-wake/models"
#endif

/* Interfaces used by the factory libopen_denoise.so. */
extern void *init_wakeup_model(const char *, const char *, const char *, int);
extern void *wakeup_init(void *);
extern int wakeup_process(void *, void *, int16_t *, int, int *, int *);
extern int wakeup_reset(void *);
extern void wakeup_destroy(void *);
extern void wakeup_model_release(void *);
extern int WakeupSet(void *, int, const float *);
extern int get_options_by_file_wake(void *, const char *, void *);

static int configure_detector(void *detector)
{
    union { int32_t integer; float real; } fields[13];
    static const int commands[] = { 0, -1, 18, 1, 3, 4, 5, 8, 13, 14, 15, 16, 6 };
    const unsigned integer_fields = 0xBB;

    for (size_t i = 0; i < sizeof(fields) / sizeof(fields[0]); i++) {
        if (integer_fields & (1U << i))
            fields[i].integer = -9999;
        else
            fields[i].real = -9999.0f;
    }
    if (access(MODEL_DIR "/saipara.ser", R_OK) != 0)
        return -1;
    get_options_by_file_wake(fields, MODEL_DIR "/saipara.ser", NULL);
    for (size_t i = 0; i < sizeof(fields) / sizeof(fields[0]); i++) {
        float value = integer_fields & (1U << i) ? fields[i].integer : fields[i].real;
        if (commands[i] >= 0 && value != -9999.0f)
            WakeupSet(detector, commands[i], &value);
    }
    return 0;
}

int main(int argc, char **argv)
{
    const int pcm_file = argc == 2 && strcmp(argv[1], "--pcm") == 0;
    if (argc != 1 && !pcm_file)
        return 2;

    void *model = init_wakeup_model(MODEL_DIR "/saires_sai.q",
                                     MODEL_DIR "/saires_sai2.q",
                                     MODEL_DIR "/saires_sai.txt", 1);
    if (!model) {
        fputs("CMCC factory wake: model initialization failed\n", stderr);
        return 1;
    }

    void *detector = wakeup_init(model);
    int status = 1;
    if (!detector || configure_detector(detector) != 0) {
        fputs("CMCC factory wake: detector initialization failed\n", stderr);
        goto out;
    }

    fputs("CMCC factory wake: ready (hemiaohemiao, 16 kHz PCM)\n", stderr);
    status = 0;
    unsigned processed = 0;
    for (;;) {
        int16_t frame[FRAME_SAMPLES];
        ssize_t bytes = pcm_file
            ? (ssize_t)fread(frame, 1, sizeof(frame), stdin)
            : recv(STDIN_FILENO, frame, sizeof(frame), MSG_TRUNC);
        if (bytes == 0)
            break;
        if (bytes < 0 && errno == EINTR)
            continue;
        if (!pcm_file && bytes == 1 && ((char *)frame)[0] == 'R') {
            wakeup_reset(detector);
            continue;
        }
        if (bytes != (ssize_t)sizeof(frame)) {
            status = !pcm_file || ferror(stdin);
            break;
        }
        int start = 0;
        int end = 0;
        if (wakeup_process(detector, model, frame, FRAME_SAMPLES, &start, &end) > 0) {
            /* The factory caller re-arms the detector after a positive result. */
            wakeup_reset(detector);
            if (pcm_file)
                puts("CMCC factory wake: detected hemiaohemiao");
            else if (send(STDIN_FILENO, "W", 1, MSG_DONTWAIT | MSG_NOSIGNAL) < 0 &&
                     errno != EAGAIN && errno != EINTR)
                break;
        }
        /* Report completed inference, independently of wake events. */
        if (!pcm_file && ++processed % 64 == 0) {
            const ssize_t sent = send(STDIN_FILENO, "P", 1, MSG_DONTWAIT | MSG_NOSIGNAL);
            if (sent < 0 && errno != EAGAIN && errno != EINTR)
                break;
        }
    }

out:
    if (detector)
        wakeup_destroy(detector);
    wakeup_model_release(model);
    return status;
}
