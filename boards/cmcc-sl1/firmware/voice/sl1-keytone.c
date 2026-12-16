// SPDX-License-Identifier: GPL-2.0-only
/* A single PCM session mixes key cues with stereo, 44.1 kHz PCM media. */
#define _GNU_SOURCE
#include <errno.h>
#include <fcntl.h>
#include <math.h>
#include <signal.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/wait.h>
#include <unistd.h>
#include "../media/sl1-speaker.h"
#ifdef CMCC_USER_EQ
#include "user-eq.h"
#endif
#define ROOT "/opt/sl1-voice"
enum { FRAMES = 441, CHUNK = FRAMES * 2, MAX_SAMPLES = 44100 * 2 };
static int16_t tone[MAX_SAMPLES];

int main(int argc, char **argv)
{
    if (argc != 3) return 2;
    int level = atoi(argv[1]);
    if (level < 0 || level >= VOLUME_LEVELS) return 2;
    FILE *source = fopen(ROOT "/sounds/adjust_volume.s16", "rb");
    if (!source) return 1;
    size_t length = fread(tone, sizeof(*tone), MAX_SAMPLES, source);
    int invalid = ferror(source) || !length || length % 2 || fgetc(source) != EOF;
    fclose(source);
    if (invalid) return 1;
    FILE *music = NULL;
    int mono = 0;
    if (*argv[2]) {
        if (strlen(argv[2]) != 32 || strspn(argv[2],"0123456789abcdef") != 32) return 2;
        char path[96];
        snprintf(path, sizeof(path), "/run/cmcc-music/%s.wav", argv[2]);
        music = fopen(path, "rb");
        /* The uploader validates the canonical PCM header before publishing the file. */
        unsigned char header[44];
        if (!music || fread(header, 1, sizeof(header), music) != sizeof(header)) return 1;
        mono = header[22] == 1;
    }
    int pcm[2];
    if (pipe2(pcm, O_CLOEXEC)) return 1;
    pid_t player = fork();
    if (player < 0) return 1;
    if (player == 0) {
        if (dup2(pcm[0], STDIN_FILENO) < 0) _exit(1);
        close(pcm[0]); close(pcm[1]);
        execl("/usr/bin/aplay", "aplay", "-q", "-D", "spk",
              "-B", "80000", "-F", "20000", "-t", "raw", "-r", "44100", "-c", "2",
              "-f", "S16_LE", (char *)NULL);
        _exit(127);
    }
    close(pcm[0]);
    signal(SIGPIPE, SIG_IGN);
    fcntl(STDIN_FILENO, F_SETFL, O_NONBLOCK);
    int idle = 0, closed = 0, pending = 0, pause = 0, status = 1;
    size_t pos = length;
    double scale = 0;
    struct speaker speaker;
    speaker_init(&speaker);
#ifdef CMCC_USER_EQ
    struct user_eq eq;
    eq_init(&eq, 44100);
#endif
    int paused = 0, phase = 0;
    while (idle < 150) {
        struct stream_event events[16];
        ssize_t n = read(STDIN_FILENO, events, sizeof(events));
        if (!n) closed = 1;
        for (ssize_t j = 0; j < n / (ssize_t)sizeof(events[0]); ++j) {
            struct stream_event ev = events[j];
            if (ev.action == STREAM_PAUSE) paused = ev.value;
            else if (ev.action == STREAM_SEEK && music && ev.value >= 0 && ev.value <= 600) {
                if (fseek(music, 44L + (mono ? 44100L : 176400L) * ev.value, SEEK_SET)) return 1;
                phase = 0;
                scale = 0;
            } else if ((ev.action == STREAM_LEVEL || ev.action == STREAM_TICK) &&
                       ev.value >= 0 && ev.value <= VOLUME_LEVELS) {
                level = ev.value;
                if (ev.action == STREAM_TICK) pending = 1;
            }
        }
        if (pos == length && pending && !pause) {
            pos = 0; pending = 0;
        }
        int16_t frame[CHUNK] = {0};
        /* A compact track is mono at half the hardware rate. Carry its phase
           across chunks since each chunk spans an odd number of output frames. */

        static int16_t held;
        size_t samples = 0;
        if (music && !paused && mono) {
            while (samples < CHUNK) {
                if (phase == 0 && fread(&held, sizeof(held), 1, music) != 1) break;
                frame[samples++] = held;
                frame[samples++] = held;
                phase ^= 1;
            }
        } else if (music && !paused) samples = fread(frame, sizeof(*frame), CHUNK, music);
        int finish = music && (closed || (!paused && samples < CHUNK));
        double target = finish || level == VOLUME_LEVELS ? 0 : pow(10.0, sl1_media_db(level) / 20.0);
        double delta = (target - scale) / FRAMES;
        if (music || pos < length || pending) idle = 0;
        else if (closed && !pause) break;
        else idle++;
        if (pause) pause--;
        if (music) {
            speaker_update(&speaker, FRAMES);
#ifdef CMCC_USER_EQ
            eq_update(&eq, FRAMES);
#endif
        }
        for (int i = 0; i < CHUNK; ++i) {
            if (!(i & 1)) {
                scale += delta;
                if (music) speaker_frame(&speaker);
            }
            double sample = 0;
            if (music) {
                sample = frame[i];
#ifdef CMCC_USER_EQ
                sample = eq_sample(&eq, i & 1, sample);
#endif
                sample = speaker_sample(&speaker, i & 1, sample);
            }
            if (finish) sample *= (FRAMES - i / 2 - 1.0) / FRAMES;
            if (pos < length) {
                sample += tone[pos++] * scale;
                if (pos == length) pause = 6;
            }
            frame[i] = lround(fmax(-32768, fmin(32767, sample)));
        }
        scale = target;
        ssize_t written;
        do written = write(pcm[1], frame, sizeof(frame)); while (written < 0 && errno == EINTR);
        if (written != sizeof(frame) || finish) break;
    }
    if (music) fclose(music);
    close(pcm[1]);
    while (waitpid(player, &status, 0) < 0 && errno == EINTR) {}
    return !WIFEXITED(status) || WEXITSTATUS(status) != 0;
}

