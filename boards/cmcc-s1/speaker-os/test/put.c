// SPDX-License-Identifier: GPL-2.0-only
// QEMU-only HTTP client. BusyBox on the device does not include curl or nc.
#include <arpa/inet.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <unistd.h>
#include <time.h>

int main(int argc, char **argv) {
    if (argc != 5) return 2;
    alarm(7);
    struct timespec start, end;
    if (clock_gettime(CLOCK_MONOTONIC, &start)) return 7;
    int fd = socket(AF_INET, SOCK_STREAM, 0);
    int lan = getenv("CMCC_WEB_LAN") != NULL;
    const char *host = lan ? "127.0.0.2" : "127.0.0.1";
    struct sockaddr_in addr = {.sin_family = AF_INET, .sin_port = htons(80),
                               .sin_addr.s_addr = inet_addr(host)};
    if (fd < 0 || connect(fd, (struct sockaddr *)&addr, sizeof addr)) return 3;
    if (dprintf(fd, "PUT /api/v1/audio/%s HTTP/1.1\r\nHost: %s\r\n"
                    "Origin: http://%s\r\nX-CMCC-Request: 1\r\n"
                    "Content-Type: application/json\r\nConnection: close\r\n"
                    "Content-Length: %zu\r\n\r\n%s", argv[1], host, host, strlen(argv[2]), argv[2]) < 0) return 4;
    char response[8192];
    size_t used = 0;
    while (used < sizeof response - 1) {
        ssize_t bytes = read(fd, response + used, sizeof response - 1 - used);
        if (bytes < 0) return 5;
        if (bytes == 0) break;
        used += (size_t)bytes;
    }
    close(fd);
    response[used] = 0;
    const char *body = strstr(response, "\r\n\r\n");
    int code = 0;
    if (!body || sscanf(response, "HTTP/1.1 %d", &code) != 1 || code != atoi(argv[3]) ||
        !strstr(body + 4, argv[4])) {
        fprintf(stderr, "Unexpected PUT response: %s\n", response);
        return 6;
    }
    if (getenv("CMCC_WEB_BENCH")) {
        if (clock_gettime(CLOCK_MONOTONIC, &end)) return 7;
        long long ns = (end.tv_sec - start.tv_sec) * 1000000000LL + end.tv_nsec - start.tv_nsec;
        printf("S1-PUT %lld\n", ns / 1000);
    }
    return 0;
}
