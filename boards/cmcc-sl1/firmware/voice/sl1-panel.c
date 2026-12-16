// SPDX-License-Identifier: GPL-2.0-only
#define _GNU_SOURCE
#include <errno.h>
#include <fcntl.h>
#include <glob.h>
#include <linux/input.h>
#include <poll.h>
#include <signal.h>
#include <stdbool.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/file.h>
#include <sys/ioctl.h>
#include <sys/wait.h>
#include <sys/socket.h>
#include <sys/un.h>
#include <sys/stat.h>
#include <ctype.h>
#include "sl1-volume.h"
#include "../media/sl1-peq-range.h"
#include <time.h>
#include <unistd.h>

#define ROOT "/opt/sl1-voice"
static volatile sig_atomic_t stopping;
static pid_t voice, player, transport;
static unsigned queued_toggles;
static bool muted, startup_prompt_active, external_light;
static int tonefd = -1;
static int gain = 45, voicefd = -1;
static long light_until, volume_due;
static const char *pending_prompt;
static int idle_rgb[3] = {28, 28, 28};
static char track[33];
static bool paused, media_muted;
static long position_ms, play_start;


static long now_ms(void)
{
    struct timespec tv;
    clock_gettime(CLOCK_MONOTONIC, &tv);
    return tv.tv_sec * 1000L + tv.tv_nsec / 1000000L;
}

static void led(int red, int green, int blue)
{
    if (external_light) return;
    static const char *const names[] = {"red", "green", "blue"};
    const int levels[] = {red, green, blue};
    for (size_t i = 0; i < 3; ++i) {
        char path[100];
        snprintf(path, sizeof(path), "/sys/class/leds/%s/brightness", names[i]);
        FILE *f = fopen(path, "w");
        if (f) { fprintf(f, "%d\n", levels[i]); fclose(f); }
    }
}

static void idle_light(void)
{
    if (muted) led(40, 0, 0);
    else led(idle_rgb[0], idle_rgb[1], idle_rgb[2]);
    light_until = 0;
}

static void stop_child(pid_t *pid, bool group)
{
    if (*pid > 0) {
        kill(group ? -*pid : *pid, SIGTERM);
        while (waitpid(*pid, NULL, 0) < 0 && errno == EINTR) {}
        *pid = 0;
    }
}

static void stop_voice(void)
{
    stop_child(&voice, true);
    if (voicefd >= 0) close(voicefd);
    voicefd = -1;
}

static void start_voice(void)
{
    if (startup_prompt_active) return;

    const char *backend = NULL;
    if (access("/run/sl1-cae-enabled", F_OK) == 0) backend = "factory";
    else if (access("/run/sl1-kws-enabled", F_OK) == 0) backend = "sherpa";
    if (!backend) return;
    int pipefd[2];
    if (pipe2(pipefd, O_CLOEXEC)) return;
    voice = fork();
    if (voice == 0) {
        setpgid(0, 0);
        dup2(pipefd[1], STDOUT_FILENO);
        close(pipefd[0]); close(pipefd[1]);
        execl(ROOT "/voice-input", "voice-input", backend, (char *)NULL);
        _exit(127);
    }
    close(pipefd[1]);
    if (voice < 0) { voice = 0; close(pipefd[0]); return; }
    setpgid(voice, voice);
    voicefd = pipefd[0];
}

static void prompt(const char *name)
{
    const char *disabled = "/run/cmcc-operation-sounds-off";
    if (!strcmp(name, "startup_ring")) disabled = "/run/cmcc-startup-chime-off";
    if (!strcmp(name, "wakeup_response_1")) disabled = "/run/cmcc-ha-wake-chime-off";
    if (access(disabled, F_OK) == 0) return;
    /* State announcements take priority over a pending key tick. */
    if (player > 0) {
        if (tonefd >= 0) { close(tonefd); tonefd = -1; }
        pending_prompt = name;
        return;
    }
    player = fork();
    if (player == 0) {
        char wav[150];
        snprintf(wav, sizeof(wav), ROOT "/sounds/%s.wav", name);
        bool startup = !strcmp(name, "startup_ring");
        const char *cached = startup ? getenv("SL1_STARTUP_WAV") : NULL;
        bool fixed = startup || !strcmp(name, "go_to_sleep_hand_1") ||
                     !strcmp(name, "cancel_sleep");
        execl("/usr/bin/aplay", "aplay",
              "-q", "-D", fixed ? "fixed_prompt" : "spk", "-B", "80000", "-F", "20000",
              cached ? cached : wav, (char *)NULL);
        _exit(127);
    }
    if (player > 0) fprintf(stderr, "prompt=%s\n", name);
}

/* Publish one complete snapshot for all ALSA playback clients. */
/* Old three-tone offsets first, then factory slots 1, 2, 4, 5, 6 and 7. */
static int tone_trim[9];
enum { EQ_ENABLED = 1, EQ_CUSTOM = 2 };
static int eq_mode = EQ_ENABLED;
static int published_percent = -1, published_trim[9], published_mode = -1;

static bool load_trims(const char *text, bool allow_legacy)
{
    bool half_db = !strncmp(text, "v2 ", 3);
    if (half_db) text += 3;
    int values[10] = {0};
    char *end;
    int count = 0;
    while (1) {
        while (isspace((unsigned char)*text)) ++text;
        if (!*text) break;
        long gain_db = strtol(text, &end, 10);
        if (count == 10 || end == text || (*end && !isspace((unsigned char)*end))) return false;
        if (half_db && count >= 3 && count < 9 &&
            sl1_limit_eq_offset(count - 3, gain_db) != gain_db) return false;
        if (count == 9 && (gain_db < 0 || gain_db > (EQ_ENABLED | EQ_CUSTOM))) return false;
        if ((!half_db || count < 3) && (gain_db < -6 || gain_db > 6)) return false;
        values[count++] = (int)gain_db;
        text = end;
    }
    if (half_db && count != 10) return false;
    for (int i = 3; i < 9; ++i) {
        int offset = half_db ? values[i] : 2 * values[i];
        values[i] = sl1_limit_eq_offset(i - 3, offset);
    }
    if (count == 10) {
        eq_mode = values[9];
    } else {
        if (count != 9 && !(allow_legacy && count == 3)) return false;
        eq_mode = EQ_ENABLED;
        for (int i = 0; i < count; ++i) if (values[i]) eq_mode |= EQ_CUSTOM;
    }
    memcpy(tone_trim, values, sizeof(tone_trim));
    return true;
}
static void publish_media(void)
{
    int percent = media_muted ? 0 : gain;
    if (published_mode == eq_mode && published_percent == percent && !memcmp(published_trim, tone_trim, sizeof(tone_trim))) return;
    FILE *f = fopen("/run/cmcc-speaker.state.new", "w");
    if (!f) return;
    bool ok = fprintf(f, "%d", percent) > 0;
    for (unsigned i=0; ok && i<9; ++i) ok = fprintf(f, " %d", (eq_mode & EQ_CUSTOM) ? tone_trim[i] : 0) > 0;
    if (ok) ok = fprintf(f, " %d 2\n", !!(eq_mode & EQ_ENABLED)) > 0;
    if (fclose(f) || !ok || chmod("/run/cmcc-speaker.state.new", 0644) ||
        rename("/run/cmcc-speaker.state.new", "/run/cmcc-speaker.state")) return;
    if (percent != published_percent) {
        struct sockaddr_un address = {.sun_family = AF_UNIX, .sun_path = "/tmp/lva-control.sock"};
        int socket_fd = socket(AF_UNIX, SOCK_DGRAM | SOCK_NONBLOCK | SOCK_CLOEXEC, 0);
        if (socket_fd >= 0) {
            char message[48];
            int length = snprintf(message, sizeof(message), "CMCC_VOLUME_STATE:%d,%d", percent, gain);
            sendto(socket_fd, message, length, 0, (struct sockaddr *)&address, sizeof(address));
            close(socket_fd);
        }
    }
    published_mode = eq_mode;
    published_percent = percent;
    memcpy(published_trim, tone_trim, sizeof(tone_trim));
}

static void volume(int step)
{
    int level = sl1_next_key_level(media_muted ? 0 : gain, step);
    if (!muted) {
        /* The S1 volume LEDs use 64:24:0. Scale that hue on our one lamp. */
        led(8 * level, 3 * level, 0);
        light_until = now_ms() + 2000;
    }
    if (media_muted && step < 0) return;
    int next = sl1_key_percent[level];
    media_muted = next == 0;
    if (next) gain = next;
    publish_media();
    volume_due = now_ms() + 220;
    fprintf(stderr, "volume_target=%d\n", next);
}

static bool send_event(int action, int value)
{
    struct stream_event event = {action, value};
    return tonefd >= 0 && write(tonefd, &event, sizeof(event)) == sizeof(event);
}

static void stream_command(bool tick)
{
    volume_due = 0;
    if (tick && access("/run/cmcc-operation-sounds-off", F_OK) == 0) {
        if (tonefd >= 0) send_event(STREAM_LEVEL, media_muted ? VOLUME_LEVELS : gain);
        return;
    }
    if (player <= 0) {
        int ctl[2];
        if (pipe2(ctl, O_CLOEXEC)) return;
        player = fork();
        if (player == 0) {
            char setting[8];
            snprintf(setting, sizeof(setting), "%d", gain);
            if (dup2(ctl[0], STDIN_FILENO) < 0) _exit(1);
            close(ctl[0]); close(ctl[1]);
            execl("/usr/bin/sl1-keytone", "sl1-keytone",
                  setting, track, (char *)NULL);
            _exit(127);
        }
        close(ctl[0]);
        if (player < 0) { close(ctl[1]); return; }
        tonefd = ctl[1];
        fprintf(stderr, "volume PCM opened\n");
    }
    if (send_event(tick ? STREAM_TICK : STREAM_LEVEL, media_muted ? VOLUME_LEVELS : gain)) return;
    if (tick) volume_due = now_ms() + 50;
}

static bool pause_track(bool value)
{
    if (!send_event(STREAM_PAUSE, value)) return false;
    if (value != paused) {
        if (value) position_ms += now_ms() - play_start;
        else play_start = now_ms();
        paused = value;
    }
    return true;
}

static void toggle_playback(void)
{
    if (track[0]) {
        if (pause_track(!paused))
            fprintf(stderr, "play_key=local %s\n", paused ? "paused" : "playing");
        return;
    }
    if (transport > 0) {
        ++queued_toggles;
        return;
    }
    transport = fork();
    if (transport == 0) {
        execl(ROOT "/play-pause", "play-pause", (char *)NULL);
        _exit(127);
    }
}

static void key(unsigned code)
{
    switch (code) {
    case KEY_VOLUMEUP: volume(1); break;
    case KEY_VOLUMEDOWN: volume(-1); break;
    case KEY_PLAYPAUSE: toggle_playback(); break;
    case KEY_MICMUTE:
        muted = !muted;
        if (muted) {
            stop_voice();
            FILE *f = fopen("/run/cmcc-mic-muted", "w");
            if (f) fclose(f);
        } else {
            unlink("/run/cmcc-mic-muted");
            start_voice();
        }
        fprintf(stderr, "mic_muted=%d\n", muted);
        idle_light();
        prompt(muted ? "go_to_sleep_hand_1" : "cancel_sleep");
        break;
    }
}

/* The panel serializes commands with GPIO events and owns the playback PCM. */
static int control_socket(const char *path, bool volume_only)
{
    struct sockaddr_un addr = {.sun_family = AF_UNIX};
    snprintf(addr.sun_path, sizeof(addr.sun_path), "%s", path);
    int fd = socket(AF_UNIX, SOCK_DGRAM | SOCK_CLOEXEC | SOCK_NONBLOCK, 0);
    if (fd < 0) return -1;
    unlink(path);
    if (bind(fd, (struct sockaddr *)&addr, sizeof(addr)) == 0) {
        if (!volume_only && chmod(path, 0600) == 0) return fd;
        /* The factory glibc runtime has no NSS files module. */
        FILE *groups = fopen("/etc/group", "r");
        if (volume_only && groups) {
            char line[512];
            unsigned gid;
            while (fgets(line, sizeof(line), groups)) {
                if (sscanf(line, "audio:%*[^:]:%u:", &gid) == 1 &&
                    chown(path, 0, gid) == 0 && chmod(path, 0660) == 0) {
                    fclose(groups);
                    return fd;
                }
            }
        }
        if (groups) fclose(groups);
    }
    close(fd);
    unlink(path);
    return -1;
}

static void control(int fd, bool volume_only)
{
    struct sockaddr_un peer;
    socklen_t len = sizeof(peer);
    char cmd[96], extra;
    ssize_t n = recvfrom(fd, cmd, sizeof(cmd)-1, 0, (struct sockaddr *)&peer, &len);
    if (n <= 0) return;
    cmd[n] = 0;
    int v, maximum, r, g, b;
    const char *error = NULL;
    if (!strcmp(cmd, "state")) {
        /* Reply below. */
    } else if (!volume_only && sscanf(cmd, "key %d%c", &v, &extra) == 1 &&
               (v == KEY_VOLUMEUP || v == KEY_VOLUMEDOWN || v == KEY_PLAYPAUSE || v == KEY_MICMUTE)) {
        key(v);
    } else if (sscanf(cmd, "volume %d%c", &v, &extra) == 1 && v >= 0 && v < 12) {
        /* Old backups store a factory level. Match its previous digital gain. */
        static const int legacy_percent[] = {10,18,25,33,40,45,47,50,56,62,64,70};
        gain = legacy_percent[v]; media_muted = false;
        if (tonefd >= 0) stream_command(false);
    } else if (sscanf(cmd, "volume-percent %d%c", &v, &extra) == 1 && v >= 0 && v <= 100) {
        media_muted = v == 0;
        if (v) gain = v;
        if (tonefd >= 0) stream_command(false);
    } else if (sscanf(cmd, "volume-scale %d %d%c", &v, &maximum, &extra) == 2 &&
               (maximum == 100 || maximum == 127) && v >= 0 && v <= maximum) {
        media_muted = v == 0;
        /* DLNA sends an absolute percentage, including one-percent steps. */
        if (v) gain = maximum == 100 ? v : sl1_phone_percent(v, maximum);
        if (tonefd >= 0) stream_command(false);
    } else if (sscanf(cmd, "media-mute %d%c", &v, &extra)==1 && (v==0 || v==1)) {
        media_muted=v;
        if (tonefd>=0) stream_command(false);
    } else if (volume_only) {
        error="volume commands only";
    } else if (!strncmp(cmd, "speaker-peq ", 12)) {
        if (!load_trims(cmd+12, false)) error = "invalid EQ gains";
    } else if (sscanf(cmd, "speaker-eq %d %d %d%c", &r, &g, &b, &extra) == 3 &&
               r >= -6 && r <= 6 && g >= -6 && g <= 6 && b >= -6 && b <= 6) {
        tone_trim[0] = r; tone_trim[1] = g; tone_trim[2] = b;
        eq_mode = EQ_ENABLED | EQ_CUSTOM;
    } else if (sscanf(cmd, "mic %d%c", &v, &extra) == 1 && (v == 0 || v == 1)) {
        if (v != muted) key(KEY_MICMUTE);
    } else if (sscanf(cmd, "rgb %d %d %d%c", &r, &g, &b, &extra) == 3 &&
               (unsigned)r <= 255 && (unsigned)g <= 255 && (unsigned)b <= 255) {
        idle_rgb[0] = r; idle_rgb[1] = g; idle_rgb[2] = b;
        idle_light();
    } else if (sscanf(cmd, "pause %d%c", &v,&extra)==1 && (v==0 || v==1) && track[0]) {
        if (!pause_track(v)) error="player unavailable";
    } else if (sscanf(cmd, "seek %d%c",&v,&extra)==1 && track[0] && v>=0 && v<=600) {
        if (!send_event(STREAM_SEEK,v)) error="player unavailable";
        else { position_ms=v*1000; play_start=now_ms(); }
    } else if (!strcmp(cmd, "stop")) {
        if (track[0] && tonefd >= 0) { close(tonefd); tonefd = -1; }
    } else if (!strncmp(cmd, "play ", 5) && strlen(cmd+5) == 32 &&
               strspn(cmd+5, "0123456789abcdef") == 32) {
        char path[96];
        snprintf(path, sizeof(path), "/run/cmcc-music/%.32s.wav", cmd+5);
        if (player > 0) error = "speaker busy";
        else if (access(path, R_OK)) error = "track unavailable";
        else {
            position_ms=0; paused=false; play_start=now_ms();
            memcpy(track, cmd+5, sizeof(track));
            stream_command(false);
            if (tonefd < 0) { track[0] = 0; error = "player unavailable"; }
        }
    } else error = "invalid panel command";
    publish_media();
    char reply[384];
    if (error) snprintf(reply, sizeof(reply), "{\"error\":\"%s\"}", error);
    else snprintf(reply, sizeof(reply),
        "{\"level\":%d,\"percent\":%d,\"sliderPercent\":%d,\"avrcpVolume\":%d,\"gainCentiDb\":%d,\"eq\":[%d,%d,%d],\"eqMode\":%d,\"peq\":[%.1f,%.1f,%.1f,%.1f,%.1f,%.1f],\"muted\":%s,\"rgb\":[%d,%d,%d],\"track\":\"%s\",\"mediaMuted\":%s,\"paused\":%s,\"position\":%ld}",
        gain, gain, media_muted ? 0 : gain,
        media_muted ? 0 : (gain * 127 + 50) / 100, (int)lround(100 * sl1_media_db(gain)), tone_trim[0], tone_trim[1], tone_trim[2],
        eq_mode, tone_trim[3]*0.5, tone_trim[4]*0.5, tone_trim[5]*0.5, tone_trim[6]*0.5, tone_trim[7]*0.5, tone_trim[8]*0.5,
        muted ? "true" : "false",
        idle_rgb[0], idle_rgb[1], idle_rgb[2], track, media_muted ? "true" : "false",
        paused && track[0] ? "true" : "false", track[0] ? (position_ms+(paused?0:now_ms()-play_start))/1000 : 0);
    sendto(fd, reply, strlen(reply), 0, (struct sockaddr *)&peer, len);
}

static void on_signal(int sig) { stopping = 1; }

int main(int argc, char **argv)
{
    if (argc != 1) return 2;
    int lock = open("/run/sl1-panel.lock", O_CREAT | O_RDWR | O_CLOEXEC, 0600);
    if (lock < 0 || flock(lock, LOCK_EX | LOCK_NB)) return 1;
    signal(SIGPIPE, SIG_IGN); signal(SIGTERM, on_signal); signal(SIGINT, on_signal);
    struct pollfd fds[10];
    nfds_t n = 3;
    fds[1] = (struct pollfd){control_socket("/run/sl1-panel.sock", false), POLLIN, 0};
    if (fds[1].fd < 0) return 1;
    fds[2] = (struct pollfd){control_socket("/run/cmcc-media-volume.sock", true), POLLIN, 0};
    glob_t paths = {0};
    external_light = getenv("CMCC_PANEL_EXTERNAL_LIGHT") != NULL;
    bool external_keys = getenv("CMCC_PANEL_EXTERNAL_KEYS") != NULL;
    if (!external_keys && !glob("/dev/input/event*", 0, NULL, &paths)) {
        for (size_t i = 0; i < paths.gl_pathc && n < 10; ++i) {
            int fd = open(paths.gl_pathv[i], O_RDONLY | O_NONBLOCK | O_CLOEXEC);
            if (fd < 0) continue;
            char name[100] = {0};
            ioctl(fd, EVIOCGNAME(sizeof(name)-1), name);
            if (!strstr(name, "gpio-keys") && !strstr(name, "matrix-keypad")) { close(fd); continue; }
            fds[n++] = (struct pollfd){fd, POLLIN, 0};
        }
    }
    globfree(&paths);
    if (!external_keys && n < 5) { fprintf(stderr, "SL1 key devices missing\n"); return 1; }
    muted = access("/run/cmcc-mic-muted", F_OK) == 0;
    if (getenv("SL1_PANEL_RESUME")) idle_light();
    else {
        if (muted) idle_light();
        else { led(0,0,32); light_until = now_ms() + 2400; }
        prompt("startup_ring");
        startup_prompt_active = player > 0;
        if (startup_prompt_active)
            fprintf(stderr, "startup playback queued at %ld ms\n", now_ms());
    }
#ifndef CMCC_USER_EQ
    FILE *saved = fopen("/run/cmcc-receiver-settings/speaker.eq", "r");
    if (saved) {
        char line[96];
        if (fgets(line, sizeof(line), saved)) load_trims(line, true);
        fclose(saved);
    }
#endif
    publish_media();
    if (!muted) start_voice();
    while (!stopping) {
        fds[0] = (struct pollfd){voicefd, POLLIN, 0};
        int count = poll(fds, n, 25);
        if (count < 0 && errno != EINTR) break;
        if (count > 0 && fds[0].revents & POLLIN) {
            char msg[160];
            ssize_t len = read(voicefd, msg, sizeof(msg)-1);
            if (len > 0) {
                msg[len] = 0;
                int direction, beam, score;
                if (!muted && sscanf(msg, "WAKE %d %d %d", &direction, &beam, &score) == 3) {
                    fprintf(stderr, "wake angle=%d beam=%d score=%d\n", direction, beam, score);
                    led(0, 24, 64); light_until = now_ms() + 1800;
                    prompt("wakeup_response_1");
                }
            }
        }
        if (count > 0 && fds[0].revents & (POLLHUP | POLLERR)) {
            stop_voice();
        }
        if (count > 0 && fds[1].revents & POLLIN) control(fds[1].fd, false);
        if (count > 0 && fds[2].revents & POLLIN) control(fds[2].fd, true);
        for (nfds_t i = 3; count > 0 && i < n; ++i) {
            struct input_event ev;
            if (!(fds[i].revents & POLLIN)) continue;
            while (read(fds[i].fd, &ev, sizeof(ev)) == sizeof(ev))
                if (ev.type == EV_KEY && ev.value == 1) key(ev.code);
        }
        if (transport > 0 && waitpid(transport, NULL, WNOHANG) == transport) {
            transport = 0;
            if (queued_toggles) { --queued_toggles; toggle_playback(); }
        }
        int player_status;
        if (player > 0 && waitpid(player, &player_status, WNOHANG) == player) {
            player = 0;
            if (tonefd >= 0) { close(tonefd); tonefd = -1; }
            track[0] = 0;
            if (startup_prompt_active) {
                startup_prompt_active = false;
                fprintf(stderr, "startup playback status=%d at %ld ms\n",
                        WIFEXITED(player_status) ? WEXITSTATUS(player_status) : -1, now_ms());
                if (!muted && !stopping) start_voice();
            }
        }
        if (player <= 0 && pending_prompt) {
            const char *next = pending_prompt;
            pending_prompt = NULL;
            prompt(next);
        }
        if ((!player || tonefd >= 0) && volume_due && now_ms() >= volume_due) stream_command(true);
        if (light_until && now_ms() >= light_until) idle_light();
    }
    stop_voice(); stop_child(&transport, false); stop_child(&player, false); led(0,0,0);
    return 0;
}
