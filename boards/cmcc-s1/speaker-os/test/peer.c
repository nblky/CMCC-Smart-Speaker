// SPDX-License-Identifier: GPL-2.0-only
// QEMU's second PL011 is a private host socket, never a physical serial port.
#include <arpa/inet.h>
#include <err.h>
#include <errno.h>
#include <fcntl.h>
#include <poll.h>
#include <stddef.h>
#include <stdio.h>
#include <string.h>
#include <sys/socket.h>
#include <sys/un.h>
#include <sys/utsname.h>
#include <termios.h>
#include <unistd.h>

static void activate(const char *cmd) {
    struct sockaddr_un local = {.sun_family = AF_UNIX};
    struct sockaddr_un voice = {.sun_family = AF_UNIX, .sun_path = "/tmp/lva-control.sock"};
    int fd = socket(AF_UNIX, SOCK_DGRAM, 0);
    char reply[8];
    if (fd < 0 || bind(fd, (void *)&local, offsetof(struct sockaddr_un, sun_path)) ||
        connect(fd, (void *)&voice, sizeof voice) || write(fd, cmd, strlen(cmd)) != (ssize_t)strlen(cmd))
        err(1, "peer: enable integration");
    if (read(fd, reply, sizeof reply) != 2 || memcmp(reply, "OK", 2)) errx(1, "peer: integration unavailable");
    close(fd);
}

static void forward(int src, int dst) {
    char data[1024];
    ssize_t n = read(src, data, sizeof data);
    if (n < 0) err(1, "peer: read");
    if (!n) _exit(0);
    for (ssize_t pos = 0; pos < n;) {
        ssize_t count = write(dst, data + pos, n - pos);
        if (count <= 0) err(1, "peer: write");
        pos += count;
    }
}

int main(int argc, char **argv) {
    struct utsname host;
    if (argc != 2 || uname(&host) || !strstr(host.release, "-cmcc-s1-virt")) return 2;
    int sendspin = !strcmp(argv[1], "sendspin");
    if (!sendspin && strcmp(argv[1], "esphome")) return 2;
    alarm(80);
    int tty = open("/dev/ttyAMA1", O_RDWR | O_NOCTTY);
    struct termios settings;
    if (tty < 0 || tcgetattr(tty, &settings)) err(1, "peer: virtual UART");
    cfmakeraw(&settings);
    settings.c_cflag |= CLOCAL | CREAD;
    if (tcsetattr(tty, TCSAFLUSH, &settings)) err(1, "peer: raw mode");
    activate(sendspin ? "CMCC_SENDSPIN:1" : "CMCC_ESPHOME:1");
    // Open TCP only once the host has sent the first handshake bytes.
    // Otherwise a cold Python import can consume the websocket hello timeout.
    struct pollfd start = {tty, POLLIN, 0};
    if (poll(&start, 1, 30000) <= 0 || !(start.revents & POLLIN)) errx(1, "peer: no host data");
    struct sockaddr_in addr = {.sin_family = AF_INET, .sin_port = htons(sendspin ? 8928 : 6053),
                               .sin_addr.s_addr = htonl(INADDR_LOOPBACK)};
    int fd;
    for (int i = 0; ; i++) {
        fd = socket(AF_INET, SOCK_STREAM, 0);
        if (fd < 0) err(1, "peer: local socket");
        if (connect(fd, (void *)&addr, sizeof addr) == 0) break;
        if (errno != ECONNREFUSED || i >= 60) err(1, "peer: local listener");
        close(fd);
        usleep(50000);
    }
    struct pollfd streams[] = {{tty, POLLIN, 0}, {fd, POLLIN, 0}};
    puts("S1-PEER connected");
    fflush(stdout);
    while (poll(streams, 2, 30000) > 0) {
        for (int i = 0; i < 2; i++) {
            if (streams[i].revents & POLLIN) forward(streams[i].fd, streams[1-i].fd);
            else if (streams[i].revents) return 1;
        }
    }
    return 1;
}
