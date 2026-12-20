// SPDX-License-Identifier: GPL-2.0-only
// One-shot S1 benchmark. Children see only the private runtime tree, no
// system /dev, user settings, microphone, mixer or existing service sockets.
#define _GNU_SOURCE
#include <grp.h>
#include <signal.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/prctl.h>
#include <sys/resource.h>
#include <sys/socket.h>
#include <sys/stat.h>
#include <sys/un.h>
#include <sys/wait.h>
#include <time.h>
#include <unistd.h>

static void require(int ok, const char *step) {
    if (!ok) {
        fprintf(stderr, "S1 isolated test failed at %s\n", step);
        exit(1);
    }
}

static int64_t micros(void) {
    struct timespec now;
    require(clock_gettime(CLOCK_MONOTONIC, &now) == 0, "clock");
    return (int64_t)now.tv_sec * 1000000 + now.tv_nsec / 1000;
}

static pid_t launch(const char *exe, int input) {
    pid_t parent = getpid(), pid = fork();
    require(pid >= 0, "fork");
    if (pid) return pid;
    if (chroot("root") || chdir("/") || setgroups(0, NULL) || setgid(65534) || setuid(65534) ||
        prctl(PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0) || prctl(PR_SET_PDEATHSIG, SIGKILL) || getppid() != parent)
        _exit(125);
    if (input >= 0 && dup2(input, STDIN_FILENO) < 0) _exit(126);
    alarm(45);
    execle(exe, exe, NULL, (char *[]){"CMCC_MODEL=CMCC-S1", "LD_LIBRARY_PATH=/lib:/usr/lib", NULL});
    _exit(127);
}

static void memory(pid_t pid, const char *name) {
    char path[64], line[256];
    unsigned long anon = 0, peak = 0, threads = 0;
    snprintf(path, sizeof(path), "/proc/%d/status", pid);
    FILE *f = fopen(path, "r");
    require(f != NULL, "process status");
    while (fgets(line, sizeof(line), f)) {
        sscanf(line, "RssAnon: %lu", &anon);
        sscanf(line, "VmHWM: %lu", &peak);
        sscanf(line, "Threads: %lu", &threads);
    }
    fclose(f);
    require(anon > 0 && peak >= anon && threads == 1, "single-thread memory");
    printf("%s anonKiB=%lu peakRssKiB=%lu threads=%lu\n", name, anon, peak, threads);
}

static void health(void) {
    pid_t pid = launch("/usr/bin/cmcc-sserverd", -1);
    const struct sockaddr_un addr = {.sun_family=AF_UNIX, .sun_path="root/run/cmcc-sserverd/api.sock"};
    int fd = -1;
    for (int i = 0; i < 150; ++i) {
        fd = socket(AF_UNIX, SOCK_STREAM | SOCK_CLOEXEC, 0);
        require(fd >= 0, "API socket");
        if (!connect(fd, (const struct sockaddr *)&addr, sizeof(addr))) break;
        close(fd); fd = -1; usleep(20000);
    }
    require(fd >= 0, "private Rust API");
    const char request[] = "GET /api/v1/health HTTP/1.1\r\nHost: localhost\r\nConnection: close\r\n\r\n";
    require(send(fd, request, sizeof(request)-1, MSG_NOSIGNAL) == sizeof(request)-1, "health request");
    char reply[1024] = {0};
    ssize_t n = recv(fd, reply, sizeof(reply)-1, MSG_WAITALL);
    close(fd);
    require(n > 0 && !strncmp(reply, "HTTP/1.1 200 OK\r\n", 17) &&
            strstr(reply, "\"service\":\"cmcc-sserverd\"") && strstr(reply, "\"model\":\"CMCC-S1\"") &&
            strstr(reply, "\"api_version\":1"), "health response");
    memory(pid, "cmcc-sserverd");
    int status;
    require(kill(pid, SIGTERM) == 0 && waitpid(pid, &status, 0) == pid && WIFSIGNALED(status) &&
            WTERMSIG(status) == SIGTERM, "Rust shutdown");
}

// Replay synthetic S16LE at 16 kHz. Keep one 256-sample packet per 16 ms,
// measuring the acknowledgement after each 1.024 s block of 64 packets.
static void replay(int fd, const char *path, int expected) {
    static unsigned char data[6 * 32768];
    memset(data, 0, sizeof(data));
    FILE *f = fopen(path, "rb");
    require(f != NULL, "synthetic audio");
    size_t size = fread(data+16000, 1, sizeof(data)-48000, f);
    require(size && !(size % 2) && feof(f) && !ferror(f), "PCM length");
    fclose(f);
    size_t bytes = (size+48000+32767) / 32768 * 32768;
    int hits = 0;
    require(send(fd, "R", 1, MSG_NOSIGNAL) == 1, "stream reset");
    int64_t start = micros(), max_ack = 0;
    for (size_t i = 0; i < bytes; i += 512) {
        int64_t due = start + (int64_t)(i/512)*16000;
        int64_t delay = due - micros();
        if (delay > 0) usleep((useconds_t)delay);
        require(send(fd, data+i, 512, MSG_NOSIGNAL) == 512, "PCM frame");
        if ((i+512)%32768) continue;
        char event;
        do {
            require(recv(fd, &event, 1, MSG_TRUNC) == 1 && (event == 'P' || event == 'W'), "KWS event");
            hits += event == 'W';
        } while (event != 'P');
        int64_t lag = micros()-due;
        if (lag > max_ack) max_ack = lag;
    }
    printf("%s hits=%d audioMs=%zu elapsedUs=%lld maxAckLagUs=%lld\n", path, hits, bytes/32,
           (long long)(micros()-start), (long long)max_ack);
    require(hits == expected, "wake count");
}

int main(void) {
    setvbuf(stdout, NULL, _IOLBF, 0);
    alarm(40);
    require(geteuid() == 0 && !access("root/usr/bin/cmcc-kws", X_OK) &&
            access("root/dev", F_OK) && access("root/proc", F_OK) && access("root/sys", F_OK), "isolated tree");
    require(mkdir("root/run", 0700) == 0 && chown("root/run", 65534, 65534) == 0, "private run dir");
    health();
    int pair[2];
    require(socketpair(AF_UNIX, SOCK_SEQPACKET | SOCK_CLOEXEC, 0, pair) == 0, "PCM socket pair");
    pid_t pid = launch("/usr/bin/cmcc-kws", pair[1]);
    close(pair[1]);
    replay(pair[0], "negative.pcm", 0);
    replay(pair[0], "positive.pcm", 1);
    replay(pair[0], "positive.pcm", 1);
    memory(pid, "cmcc-kws");
    close(pair[0]);
    int status;
    struct rusage usage;
    require(wait4(pid, &status, 0, &usage) == pid && WIFEXITED(status) && !WEXITSTATUS(status), "KWS shutdown");
    printf("KWS cpuUs=%lld\n", (long long)(usage.ru_utime.tv_sec+usage.ru_stime.tv_sec)*1000000 +
                               usage.ru_utime.tv_usec+usage.ru_stime.tv_usec);
    puts("CMCC_S1_ISOLATED_OK");
    return 0;
}
