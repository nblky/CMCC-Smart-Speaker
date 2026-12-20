// SPDX-License-Identifier: GPL-2.0-only
// QEMU-only. Exercise the packaged static Rust binary through its private
// socket. Read independently using Linux headers and the Go reference curve.
#include <err.h>
#include <fcntl.h>
#include <stddef.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/ioctl.h>
#include <sys/socket.h>
#include <sys/utsname.h>
#include <sys/un.h>
#include <time.h>
#include <unistd.h>
#include <sound/asound.h>

_Static_assert(sizeof(struct snd_ctl_card_info) == 376 && sizeof(struct snd_ctl_elem_id) == 64,
               "ALSA card and control ABI");
_Static_assert(sizeof(struct snd_ctl_elem_info) == 272 && offsetof(struct snd_ctl_elem_info, value) == 80,
               "ALSA control info ABI");
_Static_assert(sizeof(struct snd_ctl_elem_value) == 1224 && offsetof(struct snd_ctl_elem_value, value) == 72,
               "ALSA control value ABI");
_Static_assert(SNDRV_CTL_IOCTL_CARD_INFO == 0x81785501 && SNDRV_CTL_IOCTL_ELEM_INFO == 0xc1105511 &&
               SNDRV_CTL_IOCTL_ELEM_WRITE == 0xc4c85513 && SNDRV_CTL_IOCTL_ELEM_READ == 0xc4c85512,
               "ALSA ioctl ABI");

static const struct snd_ctl_elem_id media = {
    .iface = SNDRV_CTL_ELEM_IFACE_MIXER, .name = "CMCC Media Playback Volume"};
static const struct snd_ctl_elem_id mic = {
    .iface = SNDRV_CTL_ELEM_IFACE_MIXER, .name = "CMCC Mic Capture Switch"};

static void verify(int fd, struct snd_ctl_elem_id id, long expected) {
    struct snd_ctl_elem_value readback = {.id = id};
    if (ioctl(fd, SNDRV_CTL_IOCTL_ELEM_READ, &readback)) err(1, "read %s", id.name);
    const long *v = readback.value.integer.value;
    if (v[0] != expected || v[1] != expected)
        errx(1, "%s: got %ld,%ld, expected %ld on both channels", id.name, v[0], v[1], expected);
}

static void request(unsigned char level, char expected) {
    int fd = socket(AF_UNIX, SOCK_STREAM, 0);
    struct sockaddr_un addr = {.sun_family = AF_UNIX, .sun_path = "/run/cmcc-sserverd/mixer.sock"};
    // Feed a distinct prior level so every point exercises the Rust policy and ALSA.
    unsigned char frame[] = {'P', level == 1 ? 2 : 1, 0, 1, 'V', level, 0, 0, 0, 0};
    unsigned char reply[6];
    if (fd < 0 || connect(fd, (void *)&addr, sizeof addr) || write(fd, frame, sizeof frame) != sizeof frame ||
        shutdown(fd, SHUT_WR)) err(1, "mixer socket");
    ssize_t size = recv(fd, reply, sizeof reply, MSG_WAITALL);
    if (size != (expected == '+' ? 5 : 1) || reply[0] != expected ||
        (expected == '+' && (reply[1] != level || reply[2] != (level ? level : 1) || reply[4] != !level)))
        errx(1, "wrong policy reply for %u%%", level);
    close(fd);
}

static long long microseconds(void) {
    struct timespec ts;
    if (clock_gettime(CLOCK_MONOTONIC, &ts)) err(1, "clock");
    return (long long)ts.tv_sec * 1000000 + ts.tv_nsec / 1000;
}

// Exercise the satellite's own command path. Its OK acknowledges dispatch
// only. The caller must also verify the gate, both ALSA channels and KWS.
static void satellite_mic(int enabled) {
    int fd = socket(AF_UNIX, SOCK_DGRAM, 0);
    struct sockaddr_un local = {.sun_family = AF_UNIX};
    struct sockaddr_un voice = {.sun_family = AF_UNIX, .sun_path = "/tmp/lva-control.sock"};
    const char *cmd = enabled ? "CONFIG_SET_MIC_MUTE:1" : "CONFIG_SET_MIC_MUTE:0";
    char reply[8];
    alarm(6);
    if (fd < 0 || bind(fd, (void *)&local, offsetof(struct sockaddr_un, sun_path)) ||
        connect(fd, (void *)&voice, sizeof voice) || write(fd, cmd, strlen(cmd)) != (ssize_t)strlen(cmd))
        err(1, "satellite command");
    if (read(fd, reply, sizeof reply) != 2 || memcmp(reply, "OK", 2)) errx(1, "satellite rejected mic command");
    close(fd);
}

int main(int argc, char **argv) {
    alarm(30);
    struct utsname host;
    if (uname(&host) || !strstr(host.release, "-cmcc-s1-virt")) errx(1, "requires S1 QEMU kernel");
    if (argc == 2 && !strcmp(argv[1], "foreign-media")) {
        const struct sockaddr_un addr = {.sun_family = AF_UNIX, .sun_path = "/run/cmcc-media-volume.sock"};
        const unsigned char frame[] = {'L', '1', 'E', 'V', 75};
        int sock = socket(AF_UNIX, SOCK_DGRAM | SOCK_CLOEXEC, 0);
        if (sock < 0 || sendto(sock, frame, sizeof(frame), 0, (const void *)&addr, sizeof(addr)) != sizeof(frame))
            err(1, "foreign-media");
        // Structurally valid and fresh, but not sent by the active Rust instance.
        unsigned char key[16] = {'K', '1', 1, 115, 120};
        unsigned long long at = microseconds() / 1000;
        memcpy(key + 8, &at, sizeof(at));
        if (sendto(sock, key, sizeof(key), 0, (const void *)&addr, sizeof(addr)) != sizeof(key))
            err(1, "foreign-key");
        close(sock);
        return 0;
    }
    if (argc == 3 && !strcmp(argv[1], "satellite-mic")) {
        if (strcmp(argv[2], "0") && strcmp(argv[2], "1")) return 2;
        satellite_mic(atoi(argv[2]));
        return 0;
    }
    int fd = open("/dev/snd/controlC0", O_RDWR);
    if (fd < 0) err(1, "controlC0");
    if (argc >= 3 && !strcmp(argv[1], "locked")) {
        // The command inherits this open description. The kernel releases
        // both locks when it exits. Even an attempted same-value write fails.
        if (ioctl(fd, SNDRV_CTL_IOCTL_ELEM_LOCK, &media) || ioctl(fd, SNDRV_CTL_IOCTL_ELEM_LOCK, &mic))
            err(1, "lock softvol");
        execvp(argv[2], argv + 2);
        err(1, "run while locked");
    }
    if (argc == 2 && !strcmp(argv[1], "reject")) {
        request(85, '-');
        return 0;
    }
    if (argc == 2 && !strcmp(argv[1], "barrier")) {
        // A rejected frame still waits for earlier commands on the same worker.
        request(101, '-');
        return 0;
    }
    if (argc == 2 && !strcmp(argv[1], "faults")) {
        if (ioctl(fd, SNDRV_CTL_IOCTL_ELEM_REMOVE, &media)) err(1, "remove softvol");
        request(85, '-');
        struct snd_ctl_elem_info bad = {
            .id = media, .type = SNDRV_CTL_ELEM_TYPE_BOOLEAN, .count = 2,
            .access = SNDRV_CTL_ELEM_ACCESS_READWRITE, .value.integer.max = 1};
        if (ioctl(fd, SNDRV_CTL_IOCTL_ELEM_ADD, &bad) || ioctl(fd, SNDRV_CTL_IOCTL_ELEM_UNLOCK, &media))
            err(1, "create incorrect softvol");
        request(85, '-');
        verify(fd, media, 0);
        if (ioctl(fd, SNDRV_CTL_IOCTL_ELEM_REMOVE, &media)) err(1, "remove incorrect softvol");
        return 0;
    }
    int gains[101];
    FILE *curve = fopen("/run/volume.csv", "r");
    char header[128];
    if (!curve || !fgets(header, sizeof header, curve)) err(1, "read curve");
    for (int i = 0; i <= 100; i++) {
        int level;
        if (fscanf(curve, "%d,%*d,%*d,%*d,%d", &level, &gains[i]) != 2 || level != i)
            errx(1, "invalid curve at %d", i);
    }
    fclose(curve);
    if (argc == 4 && !strcmp(argv[1], "check")) {
        int level = atoi(argv[2]);
        if (level < 0 || level > 100) return 2;
        verify(fd, media, gains[level]);
        verify(fd, mic, atoi(argv[3]));
    } else if (argc == 2 && !strcmp(argv[1], "sweep")) {
        long long total = 0, elapsed[101];
        for (int i = 0; i <= 100; i++) {
            long long start = microseconds();
            request(i, '+');
            elapsed[i] = microseconds() - start;
            total += elapsed[i];
            verify(fd, media, gains[i]);
            verify(fd, mic, 0);
        }
        request(0, '+');
        verify(fd, media, 0);
        printf("S1-OS ALSA stereo sweep: 101/101 levels, %lld us total socket time\n", total);
        // Preserve the per-level samples so the host can check the sum and
        // recompute percentiles. Printing is outside the timed interval.
        printf("S1-OS ALSA socket us:");
        for (int i = 0; i <= 100; ++i) printf(" %lld", elapsed[i]);
        putchar('\n');
    } else return 2;
    return 0;
}
