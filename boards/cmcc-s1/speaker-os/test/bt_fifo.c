// SPDX-License-Identifier: GPL-2.0-only
// Link the target BlueALSA io.o with a Linux pipe in place of the player.
#define _GNU_SOURCE
#include <assert.h>
#include <errno.h>
#include <fcntl.h>
#include <poll.h>
#include <signal.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <unistd.h>
#include "ba-config.h"
#include "io.h"

struct ba_config config;
static unsigned waits, recovered, drops, released;
static int reader;
static bool drain;
static char packet[4096], received[4096];

int ba_transport_pcm_release(struct ba_transport_pcm *pcm) { released++; return 0; }
int ba_transport_pcm_bt_release(struct ba_transport_pcm *pcm) { abort(); }
enum ba_transport_pcm_signal ba_transport_pcm_signal_recv(struct ba_transport_pcm *pcm) { abort(); }

void log_message(int priority, const char *format, ...) {
    if (strstr(format, "Dropping PCM frames")) drops++;
    if (strstr(format, "PCM FIFO retry recovered")) recovered++;
}

int __real_poll(struct pollfd *, nfds_t, int);
int __wrap_poll(struct pollfd *p, nfds_t n, int timeout) {
    assert(timeout == 25 && n == 1 && p->events == POLLOUT);
    waits++;
    if (drain) assert(read(reader, received, sizeof(received)) == sizeof(received));
    return __real_poll(p, n, timeout);
}

int main(void) {
    alarm(3);
    signal(SIGPIPE, SIG_IGN);
    int fds[2];
    assert(pipe2(fds, O_NONBLOCK) == 0);
    reader = fds[0];
    struct ba_transport_pcm pcm = {.mutex = PTHREAD_MUTEX_INITIALIZER,
        .fd = fds[1], .format = BA_TRANSPORT_PCM_FORMAT_S16_2LE};
    assert(fcntl(pcm.fd, F_SETPIPE_SZ, sizeof(packet)) == sizeof(packet));
    unsetenv("CMCC_S1_BT_RETRY");
    assert(io_pcm_write(&pcm, packet, 2048) == 2048);
    assert(io_pcm_write(&pcm, packet, 2048) == 2048);
    assert(drops == 1 && !waits);
    assert(read(reader, received, 4096) == 4096);
    setenv("CMCC_S1_BT_RETRY", "1", 1);
    assert(io_pcm_write(&pcm, packet, 2048) == 2048 && !waits);
    drain = true;
    memset(packet, 42, sizeof(packet));
    assert(io_pcm_write(&pcm, packet, 2048) == 2048);
    assert(waits == 1 && recovered == 1 && drops == 1);
    assert(read(reader, received, 4096) == 4096 && !memcmp(received, packet, 4096));
    drain = false;
    assert(io_pcm_write(&pcm, packet, 2048) == 2048);
    assert(io_pcm_write(&pcm, packet, 2048) == 2048);
    assert(io_pcm_write(&pcm, packet, 2048) == 2048);
    assert(waits == 2 && drops == 3);
    assert(read(reader, received, 4096) == 4096);
    assert(io_pcm_write(&pcm, packet, 2048) == 2048);
    drain = true;
    assert(io_pcm_write(&pcm, packet, 2048) == 2048);
    assert(waits == 3 && drops == 3 && recovered == 1);
    close(reader);
    assert(io_pcm_write(&pcm, packet, 2048) == 0 && released == 1);
    close(pcm.fd);
    puts("PASS BlueALSA io.o: default drop, S1 retry, byte match, timeout, stalled bypass, recovery, closed peer");
}
