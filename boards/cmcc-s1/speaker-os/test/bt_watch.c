// SPDX-License-Identifier: GPL-2.0-only
// Optional S1 lab tool, not installed in the firmware. Never read the PCM pipe.
#define _GNU_SOURCE
#include <fcntl.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/ioctl.h>
#include <sys/stat.h>
#include <time.h>
#include <unistd.h>

#ifndef UART_STATS
#define UART_STATS "/proc/tty/driver/meson_uart"
#endif

// Do not keep a reader alive between samples. Stop when the original pipe
// disappears, even if a new stream reuses the same descriptor number.
static int queued(const char *path, const struct stat *original, int *capacity) {
    int fd = open(path, O_RDONLY | O_NONBLOCK | O_CLOEXEC | O_NOCTTY);
    if (fd < 0) return -1;
    struct stat st;
    int bytes = -1;
    if (fstat(fd, &st) == 0 && S_ISFIFO(st.st_mode) &&
            st.st_dev == original->st_dev && st.st_ino == original->st_ino) {
        *capacity = fcntl(fd, F_GETPIPE_SZ);
        if (*capacity <= 0 || ioctl(fd, FIONREAD, &bytes) < 0)
            bytes = -1;
    }
    close(fd);
    return bytes;
}

static long log_size(const char *path) {
    struct stat st;
    return lstat(path, &st) == 0 && S_ISREG(st.st_mode) ? st.st_size : -1;
}

int main(int argc, char **argv) {
    char *end;
    long count = argc == 3 ? strtol(argv[2], &end, 10) : 0;
    struct stat pipe;
    unsigned pid, fd;
    char extra;
    if (count < 1 || count > 30000 || *end ||
            sscanf(argv[1], "/proc/%u/fd/%u%c", &pid, &fd, &extra) != 2 ||
            stat(argv[1], &pipe) != 0 || !S_ISFIFO(pipe.st_mode)) {
        fprintf(stderr, "usage: bt-watch /proc/APLAY_PID/fd/PIPE_FD SAMPLES(1..30000)\n");
        return 1;
    }
    int uart = open(UART_STATS, O_RDONLY | O_CLOEXEC);
    if (uart < 0) return 2;
    setvbuf(stdout, NULL, _IOLBF, 0);
    for (long i = 0; i < count; ++i) {
        char buf[1024];
        ssize_t len = pread(uart, buf, sizeof(buf) - 1, 0);
        if (len <= 0) return 3;
        buf[len] = 0;
        char *port = strstr(buf, "\n6:");
        if (!port) return 3;
        ++port;
        port[strcspn(port, "\n")] = 0;
        char *counters = strstr(port, "tx:");
        unsigned tx, rx;
        if (!counters || sscanf(counters, "tx:%u rx:%u", &tx, &rx) != 2)
            return 3;
        int capacity = -1;
        int bytes = queued(argv[1], &pipe, &capacity);
        if (bytes < 0) return 4;
        struct timespec ts;
        if (clock_gettime(CLOCK_BOOTTIME, &ts) < 0) return 5;
        long long ms = (long long)ts.tv_sec * 1000 + ts.tv_nsec / 1000000;
        if (printf("@ %lld %u %u %d %d %ld %ld\n", ms, tx, rx, bytes, capacity,
                    log_size("/run/cmcc-bt/aplay.log"),
                    log_size("/run/cmcc-bt/bluealsa.log")) < 0) return 6;
        if (i + 1 < count) usleep(10000);
    }
    close(uart);
    return 0;
}
