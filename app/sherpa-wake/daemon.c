// SPDX-License-Identifier: GPL-2.0-only
#define _GNU_SOURCE

#include <errno.h>
#include <fcntl.h>
#include <poll.h>
#include <signal.h>
#include <stdbool.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/socket.h>
#include <sys/stat.h>
#include <sys/un.h>
#include <time.h>
#include <unistd.h>

#include "c-api.h"

#define FRAME_SAMPLES 256
#define MAX_CLIENTS 32
#define MAX_TAPS 4
#define MAX_PATH_LEN 512

struct client {
    int fd;
    pid_t peer_pid;
    const SherpaOnnxOnlineStream *stream;
    unsigned processed;
};

struct daemon_cfg {
    const char *model_dir;
    const char *keywords_file;
    const char *fallback_file;
    const char *sock_path;
    const char *pcm_sock;
    const char *cloud_flag;
    const char *pid_file;
    const char *status_file;
    int threads;
    int max_streams;
    float default_score;
    float default_threshold;
};

struct runtime_state {
    const SherpaOnnxKeywordSpotter *spotter;
    struct client clients[MAX_CLIENTS];
    int tap_fds[MAX_TAPS];
    char active_file[MAX_PATH_LEN];
    char last_match[128];
    char last_error[256];
    float active_score;
    float active_threshold;
    int active_threads;
    int keyword_count;
    unsigned reloads;
    unsigned match_seq;
    long long reloaded_at;
    long long last_match_at;
    struct stat watched_stat;
    bool watched_valid;
};

static volatile sig_atomic_t g_stop = 0;
static volatile sig_atomic_t g_reload = 0;

static void on_sigterm(int sig) {
    (void)sig;
    g_stop = 1;
}

static void on_sighup(int sig) {
    (void)sig;
    g_reload = 1;
}

static void json_escape(FILE *f, const char *s) {
    fputc('"', f);
    for (const unsigned char *p = (const unsigned char *)s; p && *p; p++) {
        switch (*p) {
        case '"': fputs("\\\"", f); break;
        case '\\': fputs("\\\\", f); break;
        case '\b': fputs("\\b", f); break;
        case '\f': fputs("\\f", f); break;
        case '\n': fputs("\\n", f); break;
        case '\r': fputs("\\r", f); break;
        case '\t': fputs("\\t", f); break;
        default:
            if (*p < 0x20) {
                fprintf(f, "\\u%04x", (unsigned)*p);
            } else {
                fputc(*p, f);
            }
            break;
        }
    }
    fputc('"', f);
}

static void ensure_parent_dir(const char *path) {
    char dir[MAX_PATH_LEN];
    snprintf(dir, sizeof(dir), "%s", path);
    char *slash = strrchr(dir, '/');
    if (slash && slash != dir) {
        *slash = '\0';
        mkdir(dir, 0755);
    }
}

static void write_status(const struct daemon_cfg *cfg, const struct runtime_state *st) {
    if (!cfg->status_file || !cfg->status_file[0])
        return;
    ensure_parent_dir(cfg->status_file);
    char tmp[MAX_PATH_LEN];
    snprintf(tmp, sizeof(tmp), "%s.tmp", cfg->status_file);
    FILE *f = fopen(tmp, "w");
    if (!f)
        return;
    fprintf(f, "{\n");
    fprintf(f, "  \"ready\": %s,\n", st->spotter ? "true" : "false");
    fprintf(f, "  \"keywordsFile\": ");
    json_escape(f, st->active_file);
    fprintf(f, ",\n  \"keywordCount\": %d,\n", st->keyword_count);
    fprintf(f, "  \"score\": %.3f,\n", st->active_score);
    fprintf(f, "  \"threshold\": %.3f,\n", st->active_threshold);
    fprintf(f, "  \"threads\": %d,\n", st->active_threads);
    fprintf(f, "  \"reloads\": %u,\n", st->reloads);
    fprintf(f, "  \"reloadedAt\": %lld,\n", st->reloaded_at);
    fprintf(f, "  \"lastMatch\": ");
    json_escape(f, st->last_match);
    fprintf(f, ",\n  \"lastMatchAt\": %lld,\n", st->last_match_at);
    fprintf(f, "  \"matchSeq\": %u,\n", st->match_seq);
    fprintf(f, "  \"error\": ");
    json_escape(f, st->last_error);
    fprintf(f, "\n}\n");
    if (fclose(f) == 0) {
        rename(tmp, cfg->status_file);
    } else {
        unlink(tmp);
    }
}

static int parse_keywords_file(const char *path, float def_score, float def_thresh,
                               int def_threads, char **out_buf, int *out_count,
                               float *out_score, float *out_thresh, int *out_threads) {
    FILE *f = fopen(path, "rb");
    if (!f)
        return -1;

    size_t cap = 4096;
    size_t len = 0;
    char *buf = malloc(cap);
    if (!buf) {
        fclose(f);
        return -1;
    }
    buf[0] = '\0';

    float score = def_score;
    float thresh = def_thresh;
    int threads = def_threads < 1 ? 1 : (def_threads > 4 ? 4 : def_threads);
    int count = 0;
    char line[1024];

    while (fgets(line, sizeof(line), f)) {
        size_t n = strlen(line);
        while (n > 0 && (line[n - 1] == '\n' || line[n - 1] == '\r'))
            line[--n] = '\0';
        char *p = line;
        while (*p == ' ' || *p == '\t')
            p++;
        if (*p == '\0')
            continue;
        if (*p == '#') {
            float v = 0.0f;
            int tv = 0;
            if (sscanf(p, "# score=%f", &v) == 1 && v >= 0.5f && v <= 4.0f)
                score = v;
            else if (sscanf(p, "# threshold=%f", &v) == 1 && v >= 0.0f && v <= 1.0f)
                thresh = v;
            else if (sscanf(p, "# threads=%d", &tv) == 1 && tv >= 1 && tv <= 4)
                threads = tv;
            continue;
        }
        size_t line_len = strlen(p);
        if (len + line_len + 2 > cap) {
            size_t next = cap * 2;
            while (next < len + line_len + 2)
                next *= 2;
            char *grown = realloc(buf, next);
            if (!grown) {
                free(buf);
                fclose(f);
                return -1;
            }
            buf = grown;
            cap = next;
        }
        memcpy(buf + len, p, line_len);
        len += line_len;
        buf[len++] = '\n';
        buf[len] = '\0';
        count++;
    }
    fclose(f);

    if (count == 0) {
        free(buf);
        return -1;
    }
    *out_buf = buf;
    *out_count = count;
    *out_score = score;
    *out_thresh = thresh;
    *out_threads = threads;
    return 0;
}

static const SherpaOnnxKeywordSpotter *build_spotter_from_file(
    const struct daemon_cfg *cfg, const char *kw_path,
    int *out_count, float *out_score, float *out_thresh, int *out_threads,
    char *err_buf, size_t err_cap) {
    char *kw_buf = NULL;
    int kw_count = 0;
    float score = cfg->default_score;
    float thresh = cfg->default_threshold;
    int threads = cfg->threads;

    if (parse_keywords_file(kw_path, cfg->default_score, cfg->default_threshold, cfg->threads,
                            &kw_buf, &kw_count, &score, &thresh, &threads) != 0) {
        snprintf(err_buf, err_cap, "cannot read valid keywords from %s", kw_path);
        return NULL;
    }

    char encoder[MAX_PATH_LEN];
    char decoder[MAX_PATH_LEN];
    char joiner[MAX_PATH_LEN];
    char tokens[MAX_PATH_LEN];
    snprintf(encoder, sizeof(encoder), "%s/encoder.onnx", cfg->model_dir);
    snprintf(decoder, sizeof(decoder), "%s/decoder.onnx", cfg->model_dir);
    snprintf(joiner, sizeof(joiner), "%s/joiner.onnx", cfg->model_dir);
    snprintf(tokens, sizeof(tokens), "%s/tokens.txt", cfg->model_dir);

    SherpaOnnxKeywordSpotterConfig kcfg;
    memset(&kcfg, 0, sizeof(kcfg));
    kcfg.feat_config.sample_rate = 16000;
    kcfg.feat_config.feature_dim = 80;
    kcfg.model_config.transducer.encoder = encoder;
    kcfg.model_config.transducer.decoder = decoder;
    kcfg.model_config.transducer.joiner = joiner;
    kcfg.model_config.tokens = tokens;
    kcfg.model_config.num_threads = threads;
    kcfg.model_config.provider = "cpu";
    kcfg.max_active_paths = 4;
    kcfg.num_trailing_blanks = 1;
    kcfg.keywords_score = score;
    kcfg.keywords_threshold = thresh;
    kcfg.keywords_buf = kw_buf;
    kcfg.keywords_buf_size = (int32_t)strlen(kw_buf);

    const SherpaOnnxKeywordSpotter *spotter = SherpaOnnxCreateKeywordSpotter(&kcfg);
    free(kw_buf);
    if (!spotter) {
        snprintf(err_buf, err_cap, "SherpaOnnxCreateKeywordSpotter failed for %s", kw_path);
        return NULL;
    }
    *out_count = kw_count;
    *out_score = score;
    *out_thresh = thresh;
    *out_threads = threads;
    err_buf[0] = '\0';
    return spotter;
}

static bool client_pid_higher_priority(const struct client *a, int idx_a,
                                       const struct client *b, int idx_b) {
    bool a_pos = a->peer_pid > 0;
    bool b_pos = b->peer_pid > 0;
    if (a_pos != b_pos)
        return a_pos;
    if (a_pos && a->peer_pid != b->peer_pid)
        return a->peer_pid < b->peer_pid;
    return idx_a < idx_b;
}

static void rebalance_streams(struct runtime_state *st, int max_streams) {
    if (!st->spotter)
        return;

    int connected = 0;
    bool want[MAX_CLIENTS] = {false};
    for (int i = 0; i < MAX_CLIENTS; i++) {
        if (st->clients[i].fd >= 0)
            connected++;
    }

    if (max_streams <= 0 || connected <= max_streams) {
        for (int i = 0; i < MAX_CLIENTS; i++) {
            if (st->clients[i].fd >= 0)
                want[i] = true;
        }
    } else {
        for (int pick = 0; pick < max_streams; pick++) {
            int best = -1;
            for (int i = 0; i < MAX_CLIENTS; i++) {
                if (st->clients[i].fd < 0 || want[i])
                    continue;
                if (best < 0 || client_pid_higher_priority(&st->clients[i], i, &st->clients[best], best))
                    best = i;
            }
            if (best >= 0)
                want[best] = true;
        }
    }

    bool changed = false;
    for (int i = 0; i < MAX_CLIENTS; i++) {
        if (st->clients[i].fd >= 0 && !want[i] && st->clients[i].stream) {
            SherpaOnnxDestroyOnlineStream(st->clients[i].stream);
            st->clients[i].stream = NULL;
            changed = true;
        }
    }

    int first_active_pid = -1;
    for (int i = 0; i < MAX_CLIENTS; i++) {
        if (st->clients[i].fd < 0 || !want[i])
            continue;
        if (!st->clients[i].stream) {
            st->clients[i].stream = SherpaOnnxCreateKeywordStream(st->spotter);
            if (st->clients[i].stream)
                changed = true;
        }
        if (st->clients[i].stream && first_active_pid < 0)
            first_active_pid = (int)st->clients[i].peer_pid;
    }

    if (changed) {
        fprintf(stderr, "cmcc-sherpa-wake: active stream pid=%d (connected=%d max_streams=%d)\n",
                first_active_pid, connected, max_streams);
    }
}

static bool reload_spotter(const struct daemon_cfg *cfg, struct runtime_state *st, bool initial) {
    const char *candidates[2] = {cfg->keywords_file, cfg->fallback_file};
    char err[256] = {0};

    for (size_t i = 0; i < 2; i++) {
        const char *path = candidates[i];
        if (!path || !path[0])
            continue;
        if (!initial && i > 0 && st->spotter != NULL)
            break;

        int kw_count = 0;
        float score = cfg->default_score;
        float thresh = cfg->default_threshold;
        int threads = cfg->threads;
        const SherpaOnnxKeywordSpotter *next =
            build_spotter_from_file(cfg, path, &kw_count, &score, &thresh, &threads, err, sizeof(err));
        if (!next) {
            fprintf(stderr, "cmcc-sherpa-wake: %s\n", err);
            continue;
        }

        const SherpaOnnxOnlineStream *new_streams[MAX_CLIENTS] = {0};
        bool stream_ok = true;
        for (int c = 0; c < MAX_CLIENTS; c++) {
            if (st->clients[c].fd >= 0 && st->clients[c].stream) {
                new_streams[c] = SherpaOnnxCreateKeywordStream(next);
                if (!new_streams[c]) {
                    stream_ok = false;
                    break;
                }
            }
        }
        if (!stream_ok) {
            for (int c = 0; c < MAX_CLIENTS; c++) {
                if (new_streams[c])
                    SherpaOnnxDestroyOnlineStream(new_streams[c]);
            }
            SherpaOnnxDestroyKeywordSpotter(next);
            snprintf(err, sizeof(err), "failed to recreate client keyword streams");
            break;
        }

        for (int c = 0; c < MAX_CLIENTS; c++) {
            if (st->clients[c].fd >= 0) {
                if (st->clients[c].stream)
                    SherpaOnnxDestroyOnlineStream(st->clients[c].stream);
                st->clients[c].stream = new_streams[c];
            }
        }
        if (st->spotter)
            SherpaOnnxDestroyKeywordSpotter(st->spotter);
        st->spotter = next;
        snprintf(st->active_file, sizeof(st->active_file), "%s", path);
        st->keyword_count = kw_count;
        st->active_score = score;
        st->active_threshold = thresh;
        st->active_threads = threads;
        st->reloads++;
        st->reloaded_at = (long long)time(NULL);
        st->last_error[0] = '\0';
        struct stat sb;
        if (cfg->keywords_file && stat(cfg->keywords_file, &sb) == 0) {
            st->watched_stat = sb;
            st->watched_valid = true;
        } else {
            st->watched_valid = false;
        }
        write_status(cfg, st);
        rebalance_streams(st, cfg->max_streams);
        fprintf(stderr, "cmcc-sherpa-wake: loaded %d keyword(s) from %s (score=%.2f threshold=%.2f threads=%d)\n",
                kw_count, path, score, thresh, threads);
        return true;
    }

    snprintf(st->last_error, sizeof(st->last_error), "%s", err[0] ? err : "keyword load failed");
    write_status(cfg, st);
    return false;
}

static bool watched_file_changed(const struct daemon_cfg *cfg, struct runtime_state *st) {
    if (!cfg->keywords_file || !cfg->keywords_file[0])
        return false;
    struct stat sb;
    if (stat(cfg->keywords_file, &sb) != 0)
        return false;
    if (!st->watched_valid)
        return true;
    return sb.st_mtime != st->watched_stat.st_mtime ||
           sb.st_size != st->watched_stat.st_size ||
           sb.st_ino != st->watched_stat.st_ino;
}

static int setup_unix_listener(const char *sock_path, int sock_type, mode_t mode, int backlog) {
    ensure_parent_dir(sock_path);
    int fd = socket(AF_UNIX, sock_type | SOCK_NONBLOCK | SOCK_CLOEXEC, 0);
    if (fd < 0)
        return -1;
    unlink(sock_path);
    struct sockaddr_un addr;
    memset(&addr, 0, sizeof(addr));
    addr.sun_family = AF_UNIX;
    if (strlen(sock_path) >= sizeof(addr.sun_path)) {
        close(fd);
        errno = ENAMETOOLONG;
        return -1;
    }
    snprintf(addr.sun_path, sizeof(addr.sun_path), "%s", sock_path);
    if (bind(fd, (struct sockaddr *)&addr, sizeof(addr)) != 0) {
        close(fd);
        return -1;
    }
    chmod(sock_path, mode);
    if (listen(fd, backlog) != 0) {
        close(fd);
        return -1;
    }
    return fd;
}

static bool cloud_assistant_active(const struct daemon_cfg *cfg) {
    return cfg->cloud_flag && cfg->cloud_flag[0] && access(cfg->cloud_flag, F_OK) == 0;
}

static void forward_pcm_taps(struct runtime_state *st, const int16_t *pcm, size_t len) {
    for (int k = 0; k < MAX_TAPS; k++) {
        int fd = st->tap_fds[k];
        if (fd < 0)
            continue;
        size_t off = 0;
        while (off < len) {
            ssize_t n = send(fd, (const char *)pcm + off, len - off, MSG_DONTWAIT | MSG_NOSIGNAL);
            if (n > 0) {
                off += (size_t)n;
                continue;
            }
            if (n < 0 && errno == EINTR)
                continue;
            if (n < 0 && (errno == EAGAIN || errno == EWOULDBLOCK) && off == 0)
                break;
            close(fd);
            st->tap_fds[k] = -1;
            break;
        }
    }
}

static void close_client(struct client *c) {
    if (c->stream) {
        SherpaOnnxDestroyOnlineStream(c->stream);
        c->stream = NULL;
    }
    if (c->fd >= 0) {
        close(c->fd);
        c->fd = -1;
    }
    c->peer_pid = 0;
    c->processed = 0;
}

static void disconnect_client(struct runtime_state *st, struct client *c, int max_streams) {
    close_client(c);
    rebalance_streams(st, max_streams);
}

static void send_event(int fd, char code) {
    for (;;) {
        ssize_t sent = send(fd, &code, 1, MSG_DONTWAIT | MSG_NOSIGNAL);
        if (sent >= 0 || errno != EINTR)
            break;
    }
}

static void handle_client_msg(const struct daemon_cfg *cfg, struct runtime_state *st, struct client *c) {
    int16_t pcm[FRAME_SAMPLES];
    ssize_t bytes = recv(c->fd, pcm, sizeof(pcm), MSG_TRUNC);
    if (bytes == 0) {
        disconnect_client(st, c, cfg->max_streams);
        return;
    }
    if (bytes < 0) {
        if (errno == EINTR || errno == EAGAIN || errno == EWOULDBLOCK)
            return;
        disconnect_client(st, c, cfg->max_streams);
        return;
    }
    if (bytes == 1 && ((char *)pcm)[0] == 'R') {
        if (st->spotter && c->stream)
            SherpaOnnxResetKeywordStream(st->spotter, c->stream);
        return;
    }
    if (bytes != (ssize_t)sizeof(pcm)) {
        disconnect_client(st, c, cfg->max_streams);
        return;
    }
    if (st->spotter && c->stream) {
        forward_pcm_taps(st, pcm, sizeof(pcm));
        float samples[FRAME_SAMPLES];
        for (int i = 0; i < FRAME_SAMPLES; i++)
            samples[i] = (float)pcm[i] / 32768.0f;

        SherpaOnnxOnlineStreamAcceptWaveform(c->stream, 16000, samples, FRAME_SAMPLES);
        bool matched = false;
        while (SherpaOnnxIsKeywordStreamReady(st->spotter, c->stream)) {
            SherpaOnnxDecodeKeywordStream(st->spotter, c->stream);
            const SherpaOnnxKeywordResult *res = SherpaOnnxGetKeywordResult(st->spotter, c->stream);
            if (res) {
                if (res->keyword && res->keyword[0] != '\0') {
                    snprintf(st->last_match, sizeof(st->last_match), "%s", res->keyword);
                    st->last_match_at = (long long)time(NULL);
                    st->match_seq++;
                    fprintf(stderr, "cmcc-sherpa-wake: matched %s (#%u)\n", st->last_match, st->match_seq);
                    SherpaOnnxResetKeywordStream(st->spotter, c->stream);
                    matched = true;
                }
                SherpaOnnxDestroyKeywordResult(res);
                if (matched)
                    break;
            }
        }
        if (matched) {
            write_status(cfg, st);
            if (!cloud_assistant_active(cfg))
                send_event(c->fd, 'W');
        }
    }
    if (++c->processed % 64 == 0)
        send_event(c->fd, 'P');
}

static void write_pid_file(const char *path) {
    if (!path || !path[0])
        return;
    FILE *f = fopen(path, "w");
    if (f) {
        fprintf(f, "%ld\n", (long)getpid());
        fclose(f);
    }
}

int main(int argc, char **argv) {
    struct daemon_cfg cfg = {
        .model_dir = "/opt/cmcc-sherpa-wake/models",
        .keywords_file = "/run/cmcc-config/wake-keywords.txt",
        .fallback_file = "/opt/cmcc-sherpa-wake/default-keywords.txt",
        .sock_path = "/run/cmcc-sherpa-wake.sock",
        .pcm_sock = "/run/cmcc-sherpa-wake/pcm.sock",
        .cloud_flag = "/run/cmcc-ai-assistant.active",
        .pid_file = "/run/cmcc-sherpa-wake.pid",
        .status_file = "/run/cmcc-sherpa-wake/status.json",
        .threads = 1,
        .max_streams = 1,
        .default_score = 1.5f,
        .default_threshold = 0.25f,
    };

    for (int i = 1; i < argc; i++) {
        if (strcmp(argv[i], "-m") == 0 && i + 1 < argc)
            cfg.model_dir = argv[++i];
        else if (strcmp(argv[i], "-k") == 0 && i + 1 < argc)
            cfg.keywords_file = argv[++i];
        else if (strcmp(argv[i], "-f") == 0 && i + 1 < argc)
            cfg.fallback_file = argv[++i];
        else if (strcmp(argv[i], "-s") == 0 && i + 1 < argc)
            cfg.sock_path = argv[++i];
        else if (strcmp(argv[i], "--pcm-sock") == 0 && i + 1 < argc)
            cfg.pcm_sock = argv[++i];
        else if (strcmp(argv[i], "--cloud-flag") == 0 && i + 1 < argc)
            cfg.cloud_flag = argv[++i];
        else if (strcmp(argv[i], "-p") == 0 && i + 1 < argc)
            cfg.pid_file = argv[++i];
        else if (strcmp(argv[i], "--status") == 0 && i + 1 < argc)
            cfg.status_file = argv[++i];
        else if (strcmp(argv[i], "-t") == 0 && i + 1 < argc)
            cfg.threads = atoi(argv[++i]);
        else if (strcmp(argv[i], "--max-streams") == 0 && i + 1 < argc)
            cfg.max_streams = atoi(argv[++i]);
        else if (strcmp(argv[i], "--score") == 0 && i + 1 < argc)
            cfg.default_score = strtof(argv[++i], NULL);
        else if (strcmp(argv[i], "--threshold") == 0 && i + 1 < argc)
            cfg.default_threshold = strtof(argv[++i], NULL);
        else {
            fprintf(stderr, "Usage: %s [-m model_dir] [-k keywords] [-f fallback] [-s sock] [--pcm-sock path] [--cloud-flag path] [-p pid] [-t threads] [--max-streams n] [--score f] [--threshold f] [--status path]\n", argv[0]);
            return 2;
        }
    }
    if (cfg.threads < 1)
        cfg.threads = 1;
    if (cfg.threads > 4)
        cfg.threads = 4;
    if (cfg.max_streams < 0)
        cfg.max_streams = 0;

    struct sigaction sa_term = {.sa_handler = on_sigterm};
    struct sigaction sa_hup = {.sa_handler = on_sighup, .sa_flags = SA_RESTART};
    sigemptyset(&sa_term.sa_mask);
    sigemptyset(&sa_hup.sa_mask);
    sigaction(SIGTERM, &sa_term, NULL);
    sigaction(SIGINT, &sa_term, NULL);
    sigaction(SIGHUP, &sa_hup, NULL);
    signal(SIGPIPE, SIG_IGN);

    struct runtime_state st;
    memset(&st, 0, sizeof(st));
    for (int i = 0; i < MAX_CLIENTS; i++)
        st.clients[i].fd = -1;
    for (int i = 0; i < MAX_TAPS; i++)
        st.tap_fds[i] = -1;

    if (!reload_spotter(&cfg, &st, true))
        return 1;

    int listen_fd = setup_unix_listener(cfg.sock_path, SOCK_SEQPACKET, 0666, 16);
    if (listen_fd < 0) {
        fprintf(stderr, "cmcc-sherpa-wake: failed to bind %s: %s\n", cfg.sock_path, strerror(errno));
        SherpaOnnxDestroyKeywordSpotter(st.spotter);
        return 1;
    }
    int pcm_listen_fd = -1;
    if (cfg.pcm_sock && cfg.pcm_sock[0]) {
        pcm_listen_fd = setup_unix_listener(cfg.pcm_sock, SOCK_STREAM, 0660, 4);
        if (pcm_listen_fd < 0)
            fprintf(stderr, "cmcc-sherpa-wake: warning: failed to bind %s: %s\n", cfg.pcm_sock, strerror(errno));
    }
    write_pid_file(cfg.pid_file);

    time_t last_check = time(NULL);
    while (!g_stop) {
        if (g_reload) {
            g_reload = 0;
            reload_spotter(&cfg, &st, false);
        } else {
            time_t now = time(NULL);
            if (now != last_check) {
                last_check = now;
                if (watched_file_changed(&cfg, &st))
                    reload_spotter(&cfg, &st, false);
            }
        }

        struct pollfd pfds[2 + MAX_CLIENTS + MAX_TAPS];
        int map_kind[2 + MAX_CLIENTS + MAX_TAPS];
        int map_idx[2 + MAX_CLIENTS + MAX_TAPS];
        nfds_t nfds = 0;

        pfds[nfds].fd = listen_fd;
        pfds[nfds].events = POLLIN;
        map_kind[nfds] = 0;
        map_idx[nfds] = -1;
        nfds++;

        if (pcm_listen_fd >= 0) {
            pfds[nfds].fd = pcm_listen_fd;
            pfds[nfds].events = POLLIN;
            map_kind[nfds] = 1;
            map_idx[nfds] = -1;
            nfds++;
        }

        for (int i = 0; i < MAX_CLIENTS; i++) {
            if (st.clients[i].fd >= 0) {
                pfds[nfds].fd = st.clients[i].fd;
                pfds[nfds].events = POLLIN;
                map_kind[nfds] = 2;
                map_idx[nfds] = i;
                nfds++;
            }
        }

        for (int k = 0; k < MAX_TAPS; k++) {
            if (st.tap_fds[k] >= 0) {
                pfds[nfds].fd = st.tap_fds[k];
                pfds[nfds].events = 0;
                map_kind[nfds] = 3;
                map_idx[nfds] = k;
                nfds++;
            }
        }

        int rc = poll(pfds, nfds, 500);
        if (rc < 0) {
            if (errno == EINTR)
                continue;
            break;
        }
        if (rc == 0)
            continue;

        for (nfds_t j = 0; j < nfds; j++) {
            if (!pfds[j].revents)
                continue;
            if (map_kind[j] == 0 && (pfds[j].revents & POLLIN)) {
                for (;;) {
                    int cfd = accept(listen_fd, NULL, NULL);
                    if (cfd < 0) {
                        if (errno == EAGAIN || errno == EWOULDBLOCK || errno == EINTR)
                            break;
                        break;
                    }
                    int slot = -1;
                    for (int i = 0; i < MAX_CLIENTS; i++) {
                        if (st.clients[i].fd < 0) {
                            slot = i;
                            break;
                        }
                    }
                    if (slot < 0) {
                        close(cfd);
                        continue;
                    }
                    struct ucred cred;
                    socklen_t cred_len = sizeof(cred);
                    pid_t peer_pid = 0;
                    if (getsockopt(cfd, SOL_SOCKET, SO_PEERCRED, &cred, &cred_len) == 0 && cred.pid > 0)
                        peer_pid = cred.pid;
                    st.clients[slot].fd = cfd;
                    st.clients[slot].peer_pid = peer_pid;
                    st.clients[slot].stream = NULL;
                    st.clients[slot].processed = 0;
                    rebalance_streams(&st, cfg.max_streams);
                }
            } else if (map_kind[j] == 1 && (pfds[j].revents & POLLIN)) {
                for (;;) {
                    int tfd = accept4(pcm_listen_fd, NULL, NULL, SOCK_NONBLOCK | SOCK_CLOEXEC);
                    if (tfd < 0)
                        break;
                    int slot = -1;
                    for (int k = 0; k < MAX_TAPS; k++) {
                        if (st.tap_fds[k] < 0) {
                            slot = k;
                            break;
                        }
                    }
                    if (slot < 0) {
                        close(st.tap_fds[0]);
                        for (int k = 1; k < MAX_TAPS; k++)
                            st.tap_fds[k - 1] = st.tap_fds[k];
                        slot = MAX_TAPS - 1;
                    }
                    st.tap_fds[slot] = tfd;
                }
            } else if (map_kind[j] == 2 && (pfds[j].revents & (POLLIN | POLLERR | POLLHUP))) {
                int slot = map_idx[j];
                if (st.clients[slot].fd >= 0)
                    handle_client_msg(&cfg, &st, &st.clients[slot]);
            } else if (map_kind[j] == 3 && (pfds[j].revents & (POLLERR | POLLHUP | POLLNVAL))) {
                int slot = map_idx[j];
                if (st.tap_fds[slot] >= 0) {
                    close(st.tap_fds[slot]);
                    st.tap_fds[slot] = -1;
                }
            }
        }
    }

    for (int i = 0; i < MAX_CLIENTS; i++)
        close_client(&st.clients[i]);
    for (int k = 0; k < MAX_TAPS; k++) {
        if (st.tap_fds[k] >= 0)
            close(st.tap_fds[k]);
    }
    if (pcm_listen_fd >= 0) {
        close(pcm_listen_fd);
        unlink(cfg.pcm_sock);
    }
    close(listen_fd);
    unlink(cfg.sock_path);
    if (cfg.pid_file && cfg.pid_file[0])
        unlink(cfg.pid_file);
    if (st.spotter)
        SherpaOnnxDestroyKeywordSpotter(st.spotter);
    return 0;
}
