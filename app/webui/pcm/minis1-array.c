// SPDX-License-Identifier: GPL-2.0-only
#include <alsa/asoundlib.h>
#include <speex/speex_echo.h>
#include <stdint.h>
#include <stdio.h>
#include <string.h>
#include <sys/socket.h>
#include <sys/un.h>
#include <unistd.h>

enum { FRAME = 160, RATE = 16000, MICS = 4 };
static const struct sockaddr_un array_address = {
    .sun_family = AF_UNIX, .sun_path = "/run/cmcc-ha-data/array.sock"
};

static int open_capture(snd_pcm_t **pcm, const char *device, unsigned channels, unsigned rate)
{
    int err = snd_pcm_open(pcm, device, SND_PCM_STREAM_CAPTURE, SND_PCM_NONBLOCK);
    if (err < 0)
        return err;
    snd_pcm_nonblock(*pcm, 0);
    err = snd_pcm_set_params(*pcm, SND_PCM_FORMAT_S16_LE, SND_PCM_ACCESS_RW_INTERLEAVED,
                             channels, rate, 0, 80000);
    if (err < 0) {
        snd_pcm_close(*pcm);
        *pcm = NULL;
    }
    return err;
}

static int read_frames(snd_pcm_t *pcm, int16_t *data, unsigned frames, unsigned channels)
{
    while (frames) {
        snd_pcm_sframes_t n = snd_pcm_readi(pcm, data, frames);
        if (n == -EINTR)
            continue;
        if (n <= 0)
            return n < 0 ? (int)n : -EIO;
        frames -= n;
        data += n * channels;
    }
    return 0;
}

static int speaker_running(void)
{
    FILE *f = fopen("/proc/asound/card0/pcm0p/sub0/status", "r");
    char line[64];
    int running = f && fgets(line, sizeof(line), f) && strstr(line, "RUNNING");
    if (f)
        fclose(f);
    return running;
}

int main(void)
{
    snd_pcm_t *mic = NULL, *adc = NULL;
    int err = open_capture(&mic, "hw:0,1", MICS, RATE);
    if (err < 0)
        goto done;
    err = open_capture(&adc, "hw:0,0", 2, 3 * RATE);
    if (err < 0)
        fprintf(stderr, "MINI-S1 playback reference: %s\n", snd_strerror(err));

    int rate = RATE;
    SpeexEchoState *echo = speex_echo_state_init(FRAME, RATE / 8);
    if (!echo) {
        err = -ENOMEM;
        goto done;
    }
    speex_echo_ctl(echo, SPEEX_ECHO_SET_SAMPLING_RATE, &rate);
    int sock = socket(AF_UNIX, SOCK_DGRAM | SOCK_CLOEXEC | SOCK_NONBLOCK, 0);
    /* Both capture engines use the board audio clock. Start the prepared streams
       back-to-back and restart both after an overrun to preserve alignment. */
    err = snd_pcm_start(mic);
    if (err >= 0 && adc)
        err = snd_pcm_start(adc);
    int playing = 0;
    unsigned tick = 0;
    int16_t delay[2][FRAME] = {{0}};
    int block = 0;
    while (err >= 0) {
        int16_t input[FRAME][MICS], stereo[FRAME * 3 + 6][2], packet[FRAME][MICS + 2];
        int16_t mono[FRAME], reference[FRAME], clean[FRAME];
        err = read_frames(mic, &input[0][0], FRAME, MICS);
        if (err < 0)
            break;
        if (!adc && tick && tick % 500 == 0) {
            if (open_capture(&adc, "hw:0,0", 2, RATE * 3) >= 0 && snd_pcm_start(adc) < 0) {
                snd_pcm_close(adc);
                adc = NULL;
            }
        }
        unsigned ref_frames = FRAME * 3;
        if (adc) {
            /* Track the two DMA cursors. Playback startup and independent ADC and
               DMIC dividers can shift their relative offset during a long run. */
            snd_pcm_sframes_t pending = snd_pcm_avail(mic);
            snd_pcm_sframes_t available = snd_pcm_avail(adc);
            if (pending < 0 || available < 0) {
                err = pending < 0 ? (int)pending : (int)available;
                break;
            }
            int adjustment = (available - (pending + FRAME) * 3) / 16;
            if (adjustment > 6)
                adjustment = 6;
            if (adjustment < -6)
                adjustment = -6;
            ref_frames += adjustment;
            err = read_frames(adc, &stereo[0][0], ref_frames, 2);
            if (err < 0)
                break;
        }
        if (tick++ % 5 == 0) {
            int active = adc && speaker_running();
            if (active && !playing)
                speex_echo_state_reset(echo);
            playing = active;
        }
        for (size_t i = 0; i < FRAME; ++i) {
            int sum = 0;
            for (int ch = 0; ch < MICS; ++ch) {
                packet[i][ch] = input[i][ch];
                sum += input[i][ch];
            }
            mono[i] = sum / MICS;
            /* The mono ADC can occupy either I2S slot after playback starts. */
            sum = 0;
            unsigned first = i * ref_frames / FRAME;
            unsigned end = (i + 1) * ref_frames / FRAME;
            if (playing) {
                for (unsigned j = first; j < end; ++j)
                    sum += stereo[j][0] + stereo[j][1];
            }
            reference[i] = sum / (2 * (int)(end - first));
            packet[i][MICS] = packet[i][MICS + 1] = reference[i];
        }
        if (sock >= 0)
            sendto(sock, adc ? (void *)packet : (void *)input, adc ? sizeof(packet) : sizeof(input),
                   MSG_DONTWAIT, (const struct sockaddr *)&array_address, sizeof(array_address));
        /* Keep reference ahead of the wake input even when the ADC/DAC restarts. */
        int16_t *near = delay[block];
        if (playing) {
            /* ADC feedback is attenuated relative to the four digital microphones. */
            for (size_t i = 0; i < FRAME; ++i) {
                int v = 16 * reference[i];
                if (v < INT16_MIN)
                    v = INT16_MIN;
                if (v > INT16_MAX)
                    v = INT16_MAX;
                reference[i] = v;
            }
            speex_echo_cancellation(echo, near, reference, clean);
        }
        if (fwrite(playing ? clean : near, sizeof(int16_t), FRAME, stdout) != FRAME || fflush(stdout)) {
            err = -EPIPE;
            break;
        }
        memcpy(near, mono, sizeof(mono));
        block ^= 1;
    }
    if (sock >= 0)
        close(sock);
    speex_echo_state_destroy(echo);
done:
    if (adc)
        snd_pcm_close(adc);
    if (mic)
        snd_pcm_close(mic);
    if (err < 0)
        fprintf(stderr, "MINI-S1 capture: %s\n", snd_strerror(err));
    return err < 0;
}
