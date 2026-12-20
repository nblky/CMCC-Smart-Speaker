// SPDX-License-Identifier: GPL-2.0-only
// Use the installed BlueALSA playback header, real pipes and virtual PCM arrivals.
#define _GNU_SOURCE
#include <assert.h>
#include <errno.h>
#include <stdio.h>
#include <string.h>
#include <sys/eventfd.h>
#include <unistd.h>
#include "s1-playout.h"

enum { KIB = 1024, RATE = 44100 * 4 };
static int fifo[2], quit, tick, start, sent, limit;
static unsigned char packet[4096];
static size_t chunk;

int __wrap_clock_gettime(clockid_t id, struct timespec *ts) {
    assert(id == CLOCK_MONOTONIC);
    ts->tv_sec = tick / 1000;
    ts->tv_nsec = (tick % 1000) * 1000000L;
    return 0;
}

int __real_poll(struct pollfd *, nfds_t, int);
int __wrap_poll(struct pollfd *fds, nfds_t count, int timeout) {
    assert(count == 2 && fds[0].fd == quit && fds[1].fd == fifo[0]);
    assert(timeout > 0 && timeout <= 8 && tick - start < 540);
    int ready = __real_poll(fds, count, 0);
    if (ready) return ready;
    tick += timeout;
    if (sent < limit && tick - start >= (sent + 1) * 10) {
        memset(packet, ++sent, chunk);
        assert(write(fifo[1], packet, chunk) == (ssize_t)chunk);
    }
    return 0;
}

static void open_pipe(int kib) {
    assert(pipe2(fifo, O_NONBLOCK) == 0);
    assert(fcntl(fifo[1], F_SETPIPE_SZ, kib * KIB) == kib * KIB);
    limit = 60;
}

static int prime(struct s1_playout *state, bool xrun, int expected, int rate) {
    start = tick;
    sent = 0;
    chunk = rate / 100; // 10 ms of decoded samples
    assert(chunk <= sizeof(packet));
    assert(s1_prime(state, xrun, fifo[0], quit, rate, chunk));
    assert(state->target_ms == (unsigned)expected);
    assert(state->waited_ms == (unsigned)(tick - start));
    assert(tick - start <= expected);
    for (int i = 1; i <= sent; i++) {
        assert(read(fifo[0], packet, chunk) == (ssize_t)chunk);
        for (size_t j = 0; j < chunk; j++) assert(packet[j] == i);
    }
    return (sent + 1) * 10;
}

static void arrival(struct s1_playout *state, int gap) {
    // The pipe is empty before and after this read. Only accounting for
    // consumption can distinguish a new arrival from no change.
    tick += gap;
    assert(write(fifo[1], packet, chunk) == (ssize_t)chunk);
    assert(read(fifo[0], packet, chunk) == (ssize_t)chunk);
    s1_observe(state, fifo[0], chunk);
}

static void trial(int rate, int kib) {
    open_pipe(64);
    struct s1_playout state = { .last_xrun_ms = -1, .sample_ms = -1 };
    int reserve = prime(&state, false, 420, rate);
    assert(reserve >= 420 && reserve < 460);
    assert(fcntl(fifo[0], F_GETPIPE_SZ) == kib * KIB && state.capacity == kib * KIB);
    const int gaps[] = { 201, 285, 300, 374 };
    for (size_t i = 0; i < sizeof(gaps) / sizeof(gaps[0]); i++)
        assert(reserve > gaps[i]);
    arrival(&state, 10);
    arrival(&state, 10);
    arrival(&state, 10);
    assert(state.gap_ms == 20);
    arrival(&state, 374);
    assert(state.gap_ms == 374);
    assert(prime(&state, true, 494, rate) >= 490);
    arrival(&state, 10);
    arrival(&state, 460);
    assert(prime(&state, true, 540, rate) >= 540);
    tick += 30000;
    assert(prime(&state, true, 440, rate) >= 440);
    assert(prime(&state, true, 480, rate) >= 480);
    assert(prime(&state, false, 420, rate) >= 420);
    assert(state.gap_ms == 0);
    arrival(&state, 10);
    arrival(&state, 550); // idle, no peak
    assert(state.gap_ms == 0);
    limit = 0;
    prime(&state, false, 420, rate);
    assert(state.waited_ms == 152);
    assert(eventfd_write(quit, 1) == 0);
    assert(!s1_prime(&state, true, fifo[0], quit, rate, 0));
    eventfd_t value;
    assert(eventfd_read(quit, &value) == 0);
    close(fifo[1]);
    assert(!s1_prime(&state, true, fifo[0], quit, rate, 0));
    close(fifo[0]);
    printf("PASS %d B/s, %d KiB: cold, gaps, adaptive recovery, idle, timeout, quit, HUP\n",
            rate, kib);
}

static void backlog(void) {
    open_pipe(64);
    struct s1_playout state = { .last_xrun_ms = -1, .sample_ms = -1 };
    chunk = RATE / 100;
    for (int i = 0; i < 25; i++)
        assert(write(fifo[1], packet, chunk) == (ssize_t)chunk);
    s1_observe(&state, fifo[0], 0);
    for (int i = 0; i < 20; i++) {
        tick += 10;
        assert(read(fifo[0], packet, chunk) == (ssize_t)chunk);
        s1_observe(&state, fifo[0], chunk);
    }
    assert(state.gap_ms == 0); // draining queued audio is not an arrival
    arrival(&state, 85);
    assert(state.gap_ms == 285);
    close(fifo[0]);
    close(fifo[1]);
}

static void fallback(void) {
    open_pipe(32);
    struct s1_playout state = { .last_xrun_ms = -1, .sample_ms = -1 };
    assert(prime(&state, false, 120, RATE) == 120);
    assert(prime(&state, true, 148, RATE) == 150);
    assert(fcntl(fifo[1], F_GETPIPE_SZ) == 32768);
    limit = 0;
    prime(&state, false, 120, RATE);
    assert(state.waited_ms == 104);
    close(fifo[0]);
    close(fifo[1]);
}

static void burst(int kib, int expected) {
    open_pipe(kib);
    int accepted = 0;
    while (accepted < 20 && write(fifo[1], packet, sizeof(packet)) == sizeof(packet))
        accepted++;
    assert(accepted == expected);
    if (accepted < 20) assert(errno == EAGAIN);
    struct s1_playout state = { .last_xrun_ms = -1, .sample_ms = -1 };
    // An already-full 128 KiB pipe can start immediately.
    if (kib == 128) {
        prime(&state, false, 420, RATE);
        assert(!state.waited_ms);
    }
    for (int i = 0; i < accepted; i++)
        assert(read(fifo[0], packet, sizeof(packet)) == sizeof(packet));
    close(fifo[0]);
    close(fifo[1]);
}

int main(void) {
    alarm(4);
    quit = eventfd(0, EFD_NONBLOCK);
    assert(quit >= 0);
    trial(44100 * 4, 128);
    trial(48000 * 4, 128);
    trial(44100 * 8, 256);
    trial(48000 * 8, 256);
    trial(44100 * 2, 64);
    backlog();
    fallback();
    burst(64, 16);
    burst(128, 20);
    puts("PASS S1 backlog accounting, restricted FIFO fallback and burst writes");
    close(quit);
}
