// SPDX-License-Identifier: GPL-2.0-only
// Virtual S1 capture clock. Never installed on the board.
#include <fcntl.h>
#include <string.h>
#include <stdint.h>
#include <time.h>
#include <sys/socket.h>
#include <sys/un.h>
#include <unistd.h>

// Exercise the gateway's real per-datagram PID check from the QEMU satellite.
// These are synthetic protocol labels. Native API commands are tested separately.
static void test_media_frame(void) {
    const char *path = "/run/pace-media";
    int input = open(path, O_RDONLY | O_CLOEXEC);
    if (input < 0) return;
    unsigned char frame[12];
    ssize_t n = read(input, frame, sizeof(frame));
    close(input);
    if ((n==3 && !memcmp(frame,"V1",2)) || (n==4 && !memcmp(frame,"T1",2))) {
        struct timespec ts;
        if (clock_gettime(CLOCK_MONOTONIC, &ts) < 0) return;
        uint64_t ms = (uint64_t)ts.tv_sec * 1000 + ts.tv_nsec / 1000000;
        memcpy(frame+n, &ms, sizeof(ms));
        n += sizeof(ms);
    } else if (n != 5 || memcmp(frame, "L1", 2)) return;
    const struct sockaddr_un addr = {.sun_family = AF_UNIX, .sun_path = "/run/cmcc-media-volume.sock"};
    int fd = socket(AF_UNIX, SOCK_DGRAM | SOCK_CLOEXEC | SOCK_NONBLOCK, 0);
    if (fd < 0) return;
    if (sendto(fd, frame, n, MSG_NOSIGNAL, (const void *)&addr, sizeof(addr)) == n) unlink(path);
    close(fd);
}

long snd_pcm_readi(void *pcm, void *data, unsigned long frames) {
    (void)pcm;
    usleep(frames * 1000000UL / 16000);
    if (access("/run/pace-media", F_OK) == 0) test_media_frame();
    memset(data, 0, frames * 10 * 2);
    return (long)frames;
}
