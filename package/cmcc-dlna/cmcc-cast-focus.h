// SPDX-License-Identifier: GPL-2.0-only
#pragma once
#include <errno.h>
#include <fcntl.h>
#include <sys/file.h>
#include <unistd.h>

/* The byte records the latest play request. The flock, held until the
 * previous receiver closes its output, grants exclusive access to playback. */
#define CMCC_CAST_FOCUS "/run/cmcc-cast-focus"
enum { CMCC_AIRPLAY = 'A', CMCC_DLNA = 'D' };

static inline int cmcc_cast_wanted(int fd, char source)
{
    char requested;
    return pread(fd, &requested, 1, 0) == 1 && requested == source;
}

static inline int cmcc_cast_take(char source)
{
    int fd = open(CMCC_CAST_FOCUS, O_RDWR | O_CLOEXEC | O_NOFOLLOW);
    if (fd < 0) return -1;
    if (pwrite(fd, &source, 1, 0) == 1) {
        for (int attempt = 0; attempt < 150 && cmcc_cast_wanted(fd, source); ++attempt) {
            if (flock(fd, LOCK_EX | LOCK_NB) == 0) {
                if (cmcc_cast_wanted(fd, source)) return fd;
                break;
            }
            if (errno != EWOULDBLOCK && errno != EINTR) break;
            usleep(20000);
        }
    }
    close(fd);
    return -1;
}
