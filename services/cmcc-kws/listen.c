// SPDX-License-Identifier: GPL-2.0-only
// Single ARM64 streaming detector for the S1 post-AEC PCM socket.
#define _POSIX_C_SOURCE 200809L
#include <errno.h>
#include <fcntl.h>
#include <malloc.h>
#include <stdint.h>
#include <stdio.h>
#include <string.h>
#include <sys/socket.h>
#include <sys/stat.h>
#include <unistd.h>
#include "sherpa-onnx/c-api/c-api.h"

#define MODEL "/usr/share/cmcc-kws/"
#define FRAME 256
#define LISTEN_FRAMES 180
#define TURN_FRAMES 252
#define READY_PID "/run/cmcc-kws.pid"

#define SAVED "/run/cmcc-config/s1-wake.txt"
#define ACTIVE "/run/cmcc-kws.active"
#define WORDS 512

// One atomic settings file, one or two tokenized lines. Keep the model's
// default graph empty: the stream API *adds* words to that graph.
struct selection {
    char words[WORDS];
    ino_t inode;
};

static const SherpaOnnxOnlineStream *create(const SherpaOnnxKeywordSpotter *kws,
                                            const char *words) {
    char graph[WORDS];
    strcpy(graph, words);
    char *next = graph;
    for (int i = 0; next; ++i) {
        char *line = next;
        next = strchr(line, '\n');
        if (next) *next++ = '/';
        size_t len = strcspn(line, "/");
        char *label = memchr(line, '@', len);
        if (i >= 2 || !label || label < line + 2 || label[-1] != ' ' ||
            line + len - label <= 1 || line + len - label > 33 ||
            memchr(label+1, ' ', line + len - label - 1)) return NULL;
    }
    return SherpaOnnxCreateKeywordStreamWithKeywords(kws, graph);
}

static int load_words(const char *path, struct selection *out) {
    int fd = open(path, O_RDONLY | O_NOFOLLOW | O_CLOEXEC | O_NONBLOCK);
    if (fd < 0) return 0;
    struct stat st;
    int ok = !fstat(fd, &st) && S_ISREG(st.st_mode) && st.st_size > 0 &&
             st.st_size < WORDS && read(fd, out->words, WORDS) == st.st_size;
    close(fd);
    if (!ok) return 0;
    size_t n = st.st_size;
    if (out->words[n-1] == '\n') --n;
    out->words[n] = 0;
    out->inode = st.st_ino;
    return n && strlen(out->words) == n && !strpbrk(out->words, ":#/\r\t");
}

static void publish(const struct selection *current) {
    int fd = open(ACTIVE ".new", O_CREAT | O_WRONLY | O_CLOEXEC | O_TRUNC | O_NOFOLLOW | O_NONBLOCK, 0600);
    if (fd < 0) return;
    int n = dprintf(fd, "%ld\n%s\n", (long)getpid(), current->words);
    if (close(fd) || n <= 0 || rename(ACTIVE ".new", ACTIVE)) unlink(ACTIVE ".new");
}

static void reload(const SherpaOnnxKeywordSpotter *kws, struct selection *current,
                   const SherpaOnnxOnlineStream **active) {
    struct stat st;
    if (stat(SAVED, &st)) {
        if (*active && (errno != ENOENT || !current->inode)) return;
        st.st_ino = 0;
    }
    if (*active && current->inode == st.st_ino) return;
    struct selection candidate = {0};
    const SherpaOnnxOnlineStream *stream = NULL;
    if (st.st_ino && load_words(SAVED, &candidate)) stream = create(kws, candidate.words);
    if (!stream) {
        // Corrupt settings must not displace a working stream or prevent boot.
        if (st.st_ino && *active) {
            current->inode = st.st_ino;
            return;
        }
        if (!load_words(MODEL "keywords.txt", &candidate)) return;
        stream = create(kws, candidate.words);
        candidate.inode = st.st_ino;
    }
    if (!stream) return;
    if (*active) SherpaOnnxDestroyOnlineStream(*active);
    *active = stream;
    *current = candidate;
    publish(current);
}

static int event(char code, const char *label) {
    char data[33] = {code};
    size_t size = 1;
    if (label && strcmp(label, "和苗和苗")) {
        size_t n = strlen(label);
        if (n > sizeof(data)-1) return 0;
        memcpy(data+1, label, n);
        size += n;
    }
    ssize_t n;
    do {
        n = send(STDIN_FILENO, data, size, MSG_NOSIGNAL | MSG_DONTWAIT);
    } while (n < 0 && errno == EINTR);
    return n == (ssize_t)size || (n < 0 && errno == EAGAIN);
}

// B opens a normal turn. H opens early, E with the same ID marks chime end.
// C + id + action returns one decision. Zero and lowercase diagnostic codes
// always delegate to the satellite. Only compiled-in phrases yield actions.
static const char commands[] =
    "z àn t íng b ō f àng @P/"
    "j ì x ù b ō f àng @R/"
    "t íng zh ǐ b ō f àng @S/"
    "b ō f àng y īn y uè @M/"
    "b ō f àng g ē q ǔ @M/"
    "d ǎ k āi l án y á @B/"
    "g uān b ì l án y á @C/"
    "y īn l iàng j iā d à @U/"
    "sh ēng y īn d à d iǎn @U/"
    "y īn l iàng j iǎn x iǎo @D/"
    "sh ēng y īn x iǎo d iǎn @D/"
    "sh àng y ì sh ǒu :1.2 @A/"
    "x ià y ì sh ǒu @N";

struct turn {
    uint32_t id;
    unsigned count, first, last, hits;
    uint32_t power[TURN_FRAMES], peak;
    unsigned char bins[32];
    int start_ms, end_ms;
    unsigned chime_end, decoder_base, playback_first;
    char action, reason;
};

static int decide(const struct turn *t, char action) {
    char msg[6] = {'C', 0, 0, 0, 0, action};
    memcpy(msg + 1, &t->id, 4);
    ssize_t n;
    do {
        n = send(STDIN_FILENO, msg, sizeof(msg), MSG_NOSIGNAL | MSG_DONTWAIT);
    } while (n < 0 && errno == EINTR);
    return n == sizeof(msg) || (n < 0 && errno == EAGAIN);
}

// The S1 wake sound has two sustained partials near 792 and 940 Hz.
// During playback only, exclude tone-dominated frames from the energy
// boundary. The keyword model still receives every sample, including speech
// over the chime. Goertzel coefficients are 2*cos(2*pi*f/16000).
static float tone_energy(const int16_t *pcm, float coeff) {
    float x = 0, y = 0;
    for (int i = 0; i < FRAME; ++i) {
        float next = pcm[i] + coeff * x - y;
        y = x;
        x = next;
    }
    return x*x + y*y - coeff*x*y;
}

// S1 speaker playback leaves a brief residual about 300 ms into the
// prompt. It can be as loud as the command. Only split off a single
// isolated burst, protecting the entire last 240 ms and later speech.
static unsigned chime_onset(const struct turn *t, unsigned first, uint32_t threshold) {
    if (t->chime_end < 50 || first < 14 || first > 30 || t->last <= t->chime_end)
        return first;
    unsigned start = t->chime_end - 15, end = first, ticks = 0;
    for (unsigned i = first; i < start; ++i) {
        if (t->power[i] < threshold) continue;
        // Tone suppression may blank three frames inside this one burst.
        if (i > end + 3 || i >= first + 14 || i >= 34) {
            if (++ticks > 1 || t->power[i] >= 2 * threshold ||
                t->power[i] > t->peak / 24 || i + 8 >= start) return first;
            continue;
        }
        end = i + 1;
    }
    while (start < t->last && t->power[start] < threshold) ++start;
    return start >= end + 15 ? start : first;
}

// A faint, isolated playback tick can restart the 448 ms silence timer.
// It must be well separated from the final token and the last voiced
// frame. Preserve sustained sounds, stronger suffixes and ambiguous gaps.
static unsigned playback_offset(const struct turn *t, unsigned first, uint32_t threshold) {
    unsigned last = t->last;
    if (!t->chime_end || (int)last * 16 - t->end_ms <= 250) return last;
    unsigned i = last;
    while (i > first && t->power[i-1] >= threshold) {
        if (last - i >= 6 || t->power[i-1] >= 2 * threshold ||
            t->power[i-1] > t->peak / 24) return last;
        --i;
    }
    if ((int)i * 16 - t->end_ms < 240) return last;
    unsigned end = i;
    while (end > first && t->power[end-1] < threshold) --end;
    return end > first && i - end >= 15 ? end : last;
}

// The tail of the wake word and the transition to speaker playback can
// precede the real command by a second. Reject a split if the earlier sound
// could be a prefix: keep the last 240 ms of the chime, all later frames,
// and anything except a short residual at the very beginning or weak ticks.
static unsigned playback_onset(const struct turn *t, unsigned first, uint32_t threshold) {
    if (t->chime_end < 32 || first >= t->chime_end || t->last <= t->chime_end)
        return first;
    unsigned ticks = 0, start = t->chime_end - 15;
    if (first >= start) return first;
    for (unsigned i = first; i < start; ++i) {
        if (t->power[i] < threshold) continue;
        if (t->power[i] > t->peak / 16) return first;
        if (i >= 8 && (t->power[i] > t->peak / 64 || ++ticks > 4)) return first;
        if (i + 15 >= start) return first;
    }
    while (start < t->last && t->power[start] < threshold) ++start;
    return start;
}

// An isolated wake tail must not prevent a fresh decoder clock at chime
// end. Keep all frames for the final energy check, including the first 8.
static int keep_decoder(const struct turn *t) {
    if (t->hits) return 1;
    unsigned begin = t->count >= 32 ? 8 : 0;
    unsigned voiced = 0;
    for (unsigned i = begin; i < t->count; ++i) {
        if (t->power[i] >= 192 * 192) return 1;
        // A soft first syllable may straddle E. Resetting here loses it.
        if (i + 15 >= t->count && t->power[i] >= 64 * 64 && ++voiced >= 3) return 1;
    }
    return 0;
}

// Use relative energy and a floor, so that a quiet room and louder commands
// share the same test. Re-evaluate the edges against the peak of the whole
// utterance. A clipped beginning, negation or extra words must not be ignored.
static int endpoint(struct turn *t, const int16_t *pcm) {
    uint64_t sum = 0;
    for (int i = 0; i < FRAME; ++i) sum += (int32_t)pcm[i] * pcm[i];
    uint32_t power = sum / FRAME;
    if (t->chime_end == TURN_FRAMES && power >= 32 * 32) {
        float tones = tone_energy(pcm, 1.90404525f) + tone_energy(pcm, 1.86527805f);
        if (tones > (float)sum * (FRAME / 2) * 0.32f) power = 0;
    }
    t->power[t->count++] = power;
    if (power > t->peak) t->peak = power;
    // Estimate post-AEC background from the quietest eighth of THIS turn.
    // A fixed silence floor alone times out on continuous playback. Bound
    // the correction so a loud vowel cannot mask a soft negation.
    ++t->bins[power ? 31 - __builtin_clz(power) : 0];
    unsigned below = 0, bin = 0;
    while (below + t->bins[bin] <= (t->count - 1) / 8)
        below += t->bins[bin++];
    uint32_t threshold = t->peak / 1000;
    uint64_t noise = (uint64_t)8 << bin;
    if (noise > t->peak / 64) noise = t->peak / 64;
    if (threshold < noise) threshold = noise;
    if (threshold < 32 * 32) threshold = 32 * 32;
    unsigned first = t->count, voiced = 0;
    t->last = 0;
    for (unsigned i = 0; i < t->count; ++i) {
        if (t->power[i] < threshold) continue;
        if (!voiced++) first = i;
        t->last = i + 1;
    }
    // The speaker may take a while to start playback. Count the listening
    // budget from actual completion, with a hard cap even if E is lost.
    if (t->count >= TURN_FRAMES || t->count >= t->chime_end + LISTEN_FRAMES) {
        t->action = 0;
        t->reason = 'l';
        return 1;
    }
    if (t->count <= t->chime_end) return 0;
    unsigned elapsed = t->count - t->chime_end;
    if (elapsed >= 90 && voiced < 3) {
        t->action = 0;
        t->reason = 'q';
        return 1;
    }
    // Residual playback must not close an unmatched turn before the user
    // has had a chance to speak. Still accept a fully spoken early command.
    if (!t->hits && elapsed < 90 && t->last <= t->chime_end) return 0;
    if (voiced >= 10 && t->count - t->last >= 28) {
        if (!t->hits && (!first || t->last - first > 54)) {
            t->playback_first = playback_onset(t, first, threshold);
            // Only retry short playback phrases after the prompt. Keep
            // t->first intact for the short_command volume safeguard.
            if (t->playback_first == first) {
                unsigned onset = chime_onset(t, first, threshold);
                if (onset >= t->chime_end) t->playback_first = onset;
            }
        }
        if (t->hits == 1 && (t->action == 'P' || t->action == 'R' || t->action == 'S')) {
            if (t->start_ms >= (int)t->chime_end * 16 - 128) {
                first = chime_onset(t, first, threshold);
                t->last = playback_offset(t, first, threshold);
            }
            if (t->start_ms >= (int)t->chime_end * 16)
                first = playback_onset(t, first, threshold);
        }
        t->first = first;
        int lead = t->start_ms - (int)first * 16;
        int tail = (int)t->last * 16 - t->end_ms;
        // Allow a single extra 40 ms token step for an early start or a
        // playback command after a quiet chime. Keep the original guard
        // for later volume and Bluetooth commands.
        int after_chime = t->chime_end && first > t->chime_end &&
                          (t->action == 'P' || t->action == 'R' || t->action == 'S');
        int max_lead = first && (t->start_ms <= 320 || after_chime) ? 200 : 160;
        if (t->hits > 1) t->reason = 'm';
        else if (t->hits && (lead < -180 || lead > max_lead || tail < -120 ||
                 tail > 250 || (t->last - first) > 110)) t->reason = 'e';
        if (t->reason) t->action = 0;
        return 1;
    }
    return 0;
}

// Only replay a short, otherwise unmatched utterance. The long-phrase
// decoder has already been destroyed. Never retry a rejected candidate,
// clipped/reset turn, trailing silence timeout or a long song request.
static char short_command(const SherpaOnnxKeywordSpotter *kws, const struct turn *t,
                          const int16_t *buffer) {
    unsigned onset = t->playback_first ? t->playback_first : t->first;
    if (t->hits || t->last <= onset || t->last - onset > 54 ||
        t->count - t->last < 28 || t->count < 38 || !onset) return 0;
    const SherpaOnnxOnlineStream *stream = SherpaOnnxCreateKeywordStreamWithKeywords(kws,
        "z àn t íng @P/b ō f àng @R/y īn l iàng j iā @U/y īn l iàng j iǎn @D/"
        "sh ēng y īn j iā @U/sh ēng y īn j iǎn @D");
    if (!stream) return 0;
    unsigned first = onset > 8 ? onset - 8 : 0, hits = 0;
    char action = 0;
    for (unsigned i = first; i < t->count; ++i) {
        float samples[FRAME];
        for (int j = 0; j < FRAME; ++j)
            samples[j] = buffer[i * FRAME + j] / 32768.0f;
        SherpaOnnxOnlineStreamAcceptWaveform(stream, 16000, samples, FRAME);
        while (SherpaOnnxIsKeywordStreamReady(kws, stream)) {
            SherpaOnnxDecodeKeywordStream(kws, stream);
            const SherpaOnnxKeywordResult *r = SherpaOnnxGetKeywordResult(kws, stream);
            if (!r) { action = 0; goto out; }
            if (r->keyword && r->keyword[0]) {
                ++hits;
                if (r->count > 0 && r->timestamps) {
                    int lead = (int)(1000 * (r->start_time + r->timestamps[0])) - (int)(onset - first) * 16;
                    int tail = (int)(t->last - first) * 16 - (int)(1000 * (r->start_time + r->timestamps[r->count - 1]));
                    if (lead >= -120 && lead <= 120 && tail >= -120 && tail <= 190)
                        action = r->keyword[0];
                }
                SherpaOnnxResetKeywordStream(kws, stream);
            }
            SherpaOnnxDestroyKeywordResult(r);
        }
    }
out:
    SherpaOnnxDestroyOnlineStream(stream);
    // Never expand the acceptance window for volume changes.
    if (onset != t->first && action != 'P' && action != 'R') return 0;
    return hits == 1 ? action : 0;
}

static int listen_pcm(const SherpaOnnxKeywordSpotter *kws, struct selection *current, const SherpaOnnxOnlineStream **active) {
    const SherpaOnnxOnlineStream *stream = *active;
    int16_t pcm[FRAME];
    float samples[FRAME];
    unsigned frames = 0;
    struct turn turn = {0};
    int16_t buffer[TURN_FRAMES * FRAME];
    for (;;) {
        ssize_t n = recv(STDIN_FILENO, pcm, sizeof(pcm), MSG_TRUNC);
        if (!n) return 0;
        if (n < 0 && errno == EINTR) continue;
        if (n == 5) {
            char kind = ((char *)pcm)[0];
            uint32_t id;
            memcpy(&id, (char *)pcm + 1, 4);
            if (!id) return 1;
            if (kind == 'E') {
                if (turn.id != id || turn.chime_end != TURN_FRAMES) continue;
                turn.chime_end = turn.count;
                // Keep the decoder for early speech. With only faint playback
                // restart its clock before sherpa's 1.5 s blank reset. Retain
                // ALL energy boundaries to guard against a soft negation.
                if (keep_decoder(&turn)) continue;
                turn.decoder_base = turn.count;
            } else {
                if (kind != 'B' && kind != 'H') return 1;
                if (turn.id) memset(buffer, 0, turn.count * FRAME * sizeof(*buffer));
                turn = (struct turn){.id = id, .chime_end = kind == 'H' ? TURN_FRAMES : 0};
            }
            SherpaOnnxDestroyOnlineStream(stream);
            *active = stream = SherpaOnnxCreateKeywordStreamWithKeywords(kws, commands);
            if (!stream) return 1;
            continue;
        }
        if (n == 1 && ((char *)pcm)[0] == 'R') {
            if (turn.id && !decide(&turn, 'r')) return 1;
            if (turn.id) memset(buffer, 0, turn.count * FRAME * sizeof(*buffer));
            turn.id = 0;
            // R marks a discontinuity (mute, capture gap or dropped PCM). Discard
            // buffered features as well as the decoder state, keeping the model.
            SherpaOnnxDestroyOnlineStream(stream);
            *active = stream = create(kws, current->words);
            if (!stream) return 1;
            continue;
        }
        if (n != sizeof(pcm)) return 1;
        if (!turn.id && !(frames % 32)) {
            reload(kws, current, active);
            stream = *active;
        }
        for (int i = 0; i < FRAME; ++i) samples[i] = pcm[i] / 32768.0f;
        SherpaOnnxOnlineStreamAcceptWaveform(stream, 16000, samples, FRAME);
        while (SherpaOnnxIsKeywordStreamReady(kws, stream)) {
            SherpaOnnxDecodeKeywordStream(kws, stream);
            const SherpaOnnxKeywordResult *result = SherpaOnnxGetKeywordResult(kws, stream);
            if (!result) return 1;
            int detected = result->keyword && result->keyword[0];
            int sent = !detected || turn.id || event('W', result->keyword);
            if (detected && turn.id) {
                ++turn.hits;
                if (result->count > 0 && result->timestamps) {
                    int base_ms = 16 * turn.decoder_base;
                    turn.start_ms = base_ms + (int)(1000 * (result->start_time + result->timestamps[0]));
                    turn.end_ms = base_ms + (int)(1000 * (result->start_time + result->timestamps[result->count - 1]));
                    turn.action = result->keyword[0];
                }
            }
            SherpaOnnxDestroyKeywordResult(result);
            if (detected) {
                SherpaOnnxResetKeywordStream(kws, stream);
                if (!sent) return 1;
            }
        }
        if (turn.id) memcpy(buffer + turn.count * FRAME, pcm, sizeof(pcm));
        if (turn.id && endpoint(&turn, pcm)) {
            SherpaOnnxDestroyOnlineStream(stream);
            *active = NULL;
            if (!turn.action && !turn.reason) turn.action = short_command(kws, &turn, buffer);
            memset(buffer, 0, turn.count * FRAME * sizeof(*buffer));
            if (!decide(&turn, turn.action ? turn.action : turn.reason)) return 1;
            turn.id = 0;
            *active = stream = create(kws, current->words);
            if (!stream) return 1;
        }
        if (++frames % 64 == 0 && !event('P', NULL)) return 1;
    }
}

int main(void) {
    int type = 0;
    socklen_t len = sizeof(type);
    if (getsockopt(STDIN_FILENO, SOL_SOCKET, SO_TYPE, &type, &len) || type != SOCK_SEQPACKET)
        return 2;
    SherpaOnnxKeywordSpotterConfig config = {0};
    config.feat_config.sample_rate = 16000;
    config.feat_config.feature_dim = 80;
    config.model_config.transducer.encoder = MODEL "encoder.int8.ort";
    config.model_config.transducer.decoder = MODEL "decoder.ort";
    config.model_config.transducer.joiner = MODEL "joiner.int8.ort";
    config.model_config.tokens = MODEL "tokens.txt";
    // Map the ORT files privately to reuse cached pages. This build
    // trades extra compute for less anonymous memory. Retest on Cortex-A53.
    config.model_config.provider = "cpu:" MODEL "cpu.conf";
    // The pinned encoder identifies itself as zipformer2. Avoid creating a
    // throwaway ONNX session to detect it on every microphone unmute.
    config.model_config.model_type = "zipformer2";
    config.model_config.num_threads = 1;
    // One stream and one thread. Keep alternative token paths across chunk
    // boundaries so the keyword need not align with the start of capture.
    // Lower the token bonus together with the wider search. Increasing only
    // the path count also admits more near-homophones during speech playback.
    config.max_active_paths = 12;
    // Require a short token boundary to reject partial matches in speech.
    config.num_trailing_blanks = 3;
    config.keywords_file = MODEL "base.txt";
    config.keywords_score = 1.5f;
    config.keywords_threshold = 0.10f;
    const SherpaOnnxKeywordSpotter *kws = SherpaOnnxCreateKeywordSpotter(&config);
    if (!kws) return 1;
    struct selection current = {0};
    const SherpaOnnxOnlineStream *stream = NULL;
    reload(kws, &current, &stream);
    int status = 1;
    if (stream) {
        // Return glibc scratch pages once after initialization, off the PCM path.
        malloc_trim(0);
        // Read-only diagnostics use the PID only after checking /proc/PID/exe.
        // Publishing a hint on tmpfs must never be required for inference.
        int fd = open(READY_PID, O_CREAT | O_WRONLY | O_CLOEXEC | O_TRUNC | O_NOFOLLOW | O_NONBLOCK, 0600);
        if (fd >= 0) {
            dprintf(fd, "%ld\n", (long)getpid());
            close(fd);
        }
        fprintf(stderr, "CMCC KWS sherpa-onnx %s ready (16 kHz, 1 stream)\n", SherpaOnnxGetVersionStr());
        status = listen_pcm(kws, &current, &stream);
        unlink(ACTIVE);
        if (fd >= 0) unlink(READY_PID);
        if (stream) SherpaOnnxDestroyOnlineStream(stream);
    }
    SherpaOnnxDestroyKeywordSpotter(kws);
    return status;
}
