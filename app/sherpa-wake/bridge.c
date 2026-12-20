// SPDX-License-Identifier: GPL-2.0-only
#define _POSIX_C_SOURCE 200809L

#include <errno.h>
#include <poll.h>
#include <signal.h>
#include <stdbool.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/socket.h>
#include <sys/un.h>
#include <time.h>
#include <unistd.h>

#define FRAME_BYTES 512

static long long monotonic_ms(void) {
    struct timespec ts;
    if (clock_gettime(CLOCK_MONOTONIC, &ts) != 0)
        return 0;
    return (long long)ts.tv_sec * 1000LL + ts.tv_nsec / 1000000L;
}

static int connect_once(const char *sock_path) {
    struct sockaddr_un addr;
    memset(&addr, 0, sizeof(addr));
    addr.sun_family = AF_UNIX;
    if (strlen(sock_path) >= sizeof(addr.sun_path)) {
        errno = ENAMETOOLONG;
        return -1;
    }
    snprintf(addr.sun_path, sizeof(addr.sun_path), "%s", sock_path);

    int fd = socket(AF_UNIX, SOCK_SEQPACKET | SOCK_CLOEXEC, 0);
    if (fd < 0)
        return -1;
    if (connect(fd, (struct sockaddr *)&addr, sizeof(addr)) == 0)
        return fd;
    int err = errno;
    close(fd);
    errno = err;
    return -1;
}

static int connect_daemon(const char *sock_path) {
    for (int attempt = 0; attempt < 150; attempt++) {
        int fd = connect_once(sock_path);
        if (fd >= 0)
            return fd;
        if (errno != ENOENT && errno != ECONNREFUSED)
            return -1;
        struct timespec ts = {0, 100 * 1000 * 1000L};
        nanosleep(&ts, NULL);
    }
    errno = ETIMEDOUT;
    return -1;
}

static bool send_packet(int fd, const void *buf, size_t len) {
    for (;;) {
        ssize_t n = send(fd, buf, len, MSG_NOSIGNAL);
        if (n == (ssize_t)len)
            return true;
        if (n < 0 && errno == EINTR)
            continue;
        return false;
    }
}

static bool send_nonblock(int fd, const void *buf, size_t len, int *err_out) {
    for (;;) {
        ssize_t n = send(fd, buf, len, MSG_DONTWAIT | MSG_NOSIGNAL);
        if (n == (ssize_t)len) {
            *err_out = 0;
            return true;
        }
        if (n < 0 && errno == EINTR)
            continue;
        *err_out = (n < 0) ? errno : EIO;
        return false;
    }
}

static int run_pcm_mode(int daemon_fd) {
    uint8_t frame[FRAME_BYTES];
    int status = 0;

    for (;;) {
        size_t n = fread(frame, 1, sizeof(frame), stdin);
        if (n == 0) {
            if (ferror(stdin))
                status = 1;
            break;
        }
        if (n != sizeof(frame)) {
            status = ferror(stdin) ? 1 : 0;
            break;
        }
        if (!send_packet(daemon_fd, frame, sizeof(frame))) {
            status = 1;
            break;
        }
        char ev = 0;
        for (;;) {
            ssize_t r = recv(daemon_fd, &ev, 1, MSG_DONTWAIT);
            if (r == 1) {
                if (ev == 'W')
                    puts("CMCC sherpa wake: detected keyword");
            } else {
                break;
            }
        }
    }
    return status;
}

static int run_socket_relay(const char *sock_path) {
    uint8_t buf[FRAME_BYTES];
    int daemon_fd = connect_once(sock_path);
    bool need_reset = false;
    long long last_try_ms = monotonic_ms();

    for (;;) {
        if (daemon_fd < 0) {
            long long now_ms = monotonic_ms();
            if (now_ms - last_try_ms >= 250) {
                last_try_ms = now_ms;
                daemon_fd = connect_once(sock_path);
                need_reset = false;
            }
        }

        struct pollfd pfds[2];
        nfds_t nfds = 1;
        pfds[0].fd = STDIN_FILENO;
        pfds[0].events = POLLIN;
        pfds[0].revents = 0;
        if (daemon_fd >= 0) {
            pfds[1].fd = daemon_fd;
            pfds[1].events = POLLIN;
            pfds[1].revents = 0;
            nfds = 2;
        }

        int rc = poll(pfds, nfds, daemon_fd < 0 ? 250 : -1);
        if (rc < 0) {
            if (errno == EINTR)
                continue;
            if (daemon_fd >= 0)
                close(daemon_fd);
            return 1;
        }

        if (pfds[0].revents & (POLLIN | POLLHUP | POLLERR)) {
            ssize_t n = recv(STDIN_FILENO, buf, sizeof(buf), MSG_TRUNC);
            if (n == 0) {
                if (daemon_fd >= 0)
                    close(daemon_fd);
                return 0;
            }
            if (n < 0) {
                if (errno == EINTR || errno == EAGAIN || errno == EWOULDBLOCK)
                    continue;
                if (daemon_fd >= 0)
                    close(daemon_fd);
                return 1;
            }
            if (n != 1 && n != FRAME_BYTES) {
                if (daemon_fd >= 0)
                    close(daemon_fd);
                return 1;
            }
            if (daemon_fd >= 0) {
                int err = 0;
                if (n == 1 && buf[0] == 'R') {
                    if (send_nonblock(daemon_fd, "R", 1, &err)) {
                        need_reset = false;
                    } else if (err == EAGAIN || err == EWOULDBLOCK) {
                        need_reset = true;
                    } else {
                        close(daemon_fd);
                        daemon_fd = -1;
                        need_reset = false;
                        last_try_ms = monotonic_ms();
                    }
                } else {
                    if (need_reset) {
                        if (send_nonblock(daemon_fd, "R", 1, &err)) {
                            need_reset = false;
                        } else if (err != EAGAIN && err != EWOULDBLOCK) {
                            close(daemon_fd);
                            daemon_fd = -1;
                            need_reset = false;
                            last_try_ms = monotonic_ms();
                        }
                    }
                    if (daemon_fd >= 0 && !need_reset) {
                        if (!send_nonblock(daemon_fd, buf, (size_t)n, &err)) {
                            if (err == EAGAIN || err == EWOULDBLOCK) {
                                need_reset = true;
                            } else {
                                close(daemon_fd);
                                daemon_fd = -1;
                                need_reset = false;
                                last_try_ms = monotonic_ms();
                            }
                        }
                    }
                }
            }
        }

        if (daemon_fd >= 0 && nfds == 2 && (pfds[1].revents & (POLLIN | POLLHUP | POLLERR))) {
            for (;;) {
                char ev = 0;
                ssize_t n = recv(daemon_fd, &ev, 1, MSG_DONTWAIT);
                if (n > 0) {
                    if (!send_packet(STDIN_FILENO, &ev, 1)) {
                        close(daemon_fd);
                        return 1;
                    }
                    continue;
                }
                if (n < 0 && errno == EINTR)
                    continue;
                if (n < 0 && (errno == EAGAIN || errno == EWOULDBLOCK))
                    break;
                close(daemon_fd);
                daemon_fd = -1;
                need_reset = false;
                last_try_ms = monotonic_ms();
                break;
            }
        }
    }
}

int main(int argc, char **argv) {
    bool pcm_mode = false;
    const char *sock_path = getenv("CMCC_WAKE_SOCK");
    if (!sock_path || !sock_path[0])
        sock_path = "/run/cmcc-sherpa-wake.sock";

    if (argc == 2 && strcmp(argv[1], "--pcm") == 0) {
        pcm_mode = true;
    } else if (argc != 1) {
        return 2;
    }

    signal(SIGPIPE, SIG_IGN);
    if (!pcm_mode)
        return run_socket_relay(sock_path);

    int daemon_fd = connect_daemon(sock_path);
    if (daemon_fd < 0) {
        fprintf(stderr, "cmcc-sherpa-wake-bridge: connect %s: %s\n", sock_path, strerror(errno));
        return 1;
    }

    int rc = run_pcm_mode(daemon_fd);
    close(daemon_fd);
    return rc;
}
