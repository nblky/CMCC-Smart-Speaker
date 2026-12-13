#define _GNU_SOURCE
#include <errno.h>
#include <fcntl.h>
#include <glob.h>
#include <linux/perf_event.h>
#include <linux/watchdog.h>
#include <sched.h>
#include <signal.h>
#include <stdatomic.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/mount.h>
#include <sys/ioctl.h>
#include <sys/mman.h>
#include <sys/reboot.h>
#include <sys/resource.h>
#include <sys/stat.h>
#include <sys/syscall.h>
#include <sys/wait.h>
#include <time.h>
#include <unistd.h>

#define POLICY "/sys/devices/system/cpu/cpufreq/policy0/"
#define ZONE "/sys/class/thermal/thermal_zone0/"
#define FAULT "/sys/module/scpi_hwmon/parameters/s1_test_timeout"
#define CORES 4
#define EXPECTED 694140833U

static char temperature[256];
static pid_t worker[CORES];
static int cycles[CORES];
static struct progress {
    _Atomic uint32_t passes[CORES];
    _Atomic uint64_t deadline;
} *progress;

static int number(const char *path) {
    int value = -1;
    FILE *file = fopen(path, "r");
    if (!file) return -1;
    if (fscanf(file, "%d", &value) != 1) value = -1;
    fclose(file);
    return value;
}

static int set(const char *path, const char *value) {
    int fd = open(path, O_WRONLY);
    if (fd < 0) return -1;
    int ok = write(fd, value, strlen(value)) == (ssize_t)strlen(value);
    close(fd);
    return ok ? 0 : -1;
}

static int stop_workers(void) {
    int errors = 0;
    for (int i = 0; i < CORES; i++) {
        if (worker[i] <= 0) continue;
        kill(worker[i], SIGKILL);
        int status;
        if (waitpid(worker[i], &status, 0) != worker[i] ||
            !WIFSIGNALED(status) || WTERMSIG(status) != SIGKILL) errors++;
        worker[i] = 0;
    }
    return errors;
}

static void finish(const char *result) {
    int errors = stop_workers();
    errors += set(POLICY "scaling_governor", "powersave") != 0;
    errors += set(POLICY "scaling_max_freq", "1200000") != 0;
    usleep(100000);
    int final = number(POLICY "scaling_cur_freq");
    if ((errors || final != 100000) && !strcmp(result, "OK")) result = "shutdown error";
    printf("DVFS END %s final_khz=%d errors=%d\n", result, final, errors);
    sleep(2);
    reboot(RB_AUTOBOOT);
    for (;;) pause();
}

static uint64_t nanoseconds(void) {
    struct timespec ts;
    clock_gettime(CLOCK_MONOTONIC_RAW, &ts);
    return (uint64_t)ts.tv_sec * 1000000000 + ts.tv_nsec;
}

static int get_temp(void) {
    uint64_t start = nanoseconds();
    errno = 0;
    int temp = number(temperature);
    if (temp <= 0 || temp >= 65000) {
        int error = errno;
        uint64_t elapsed = nanoseconds() - start;
        set(POLICY "scaling_governor", "powersave");
        stop_workers();
        printf("DVFS temperature guard raw=%d errno=%d read_us=%llu\n",
               temp, error, (unsigned long long)(elapsed / 1000));
        for (int i = 0; i < 4; i++) {
            usleep(200000);
            printf("DVFS idle temp_mC=%d\n", number(temperature));
        }
        finish("temperature guard");
    }
    return temp;
}

static void check_pwm(int khz) {
    unsigned int b, d;
    FILE *file = fopen("/proc/s1_pwm", "r");
    if (!file) finish("PWM unavailable");
    int fields = fscanf(file, "%x %x", &b, &d);
    fclose(file);
    if (fields != 2) finish("PWM read failed");
    printf("DVFS PWM khz=%d B=%08x D=%08x\n", khz, b, d);
    if (b != d) finish("PWM pair mismatch");
    if (khz <= 1000000) {
        if (b != 0x000e000e) finish("idle PWM mismatch");
    } else if (b != 0x00090013 && !(khz > 1200000 && b == 0x00040018)) {
        finish("unexpected performance PWM");
    }
}

static void check_limit(const char *stage, int low, int high, int attempts) {
    int limit, actual;
    do {
        usleep(100000);
        limit = number(POLICY "scaling_max_freq");
        actual = number(POLICY "scaling_cur_freq");
        if (limit >= low && limit <= high && actual == limit) break;
    } while (--attempts);
    printf("DVFS thermal %s limit=%d actual=%d real_mC=%d\n", stage, limit, actual, get_temp());
    if (!attempts) finish("thermal limit mismatch");
}

static void thermal_test(void) {
    int temp = number(ZONE "temp");
    printf("DVFS thermal zone=%d hwmon=%d\n", temp, get_temp());
    if (temp <= 0 || temp >= 50000 || set(POLICY "scaling_max_freq", "1200000") ||
        set(POLICY "scaling_governor", "performance"))
        finish("thermal preflight");
    if (set(ZONE "emul_temp", "71000")) finish("cannot emulate warm trip");
    check_limit("71C", 667000, 1000000, 15);
    if (set(ZONE "emul_temp", "81000")) finish("cannot emulate high trip");
    check_limit("81C", 100000, 500000, 15);
    if (set(ZONE "emul_temp", "0")) finish("cannot clear emulation");
    check_limit("cooled", 1200000, 1200000, 15);
    if (set(POLICY "scaling_max_freq", "1000000") || set(FAULT, "1"))
        finish("cannot inject sensor fault");
    check_limit("timeout", 500000, 500000, 20);
    if (set(FAULT, "0")) finish("cannot clear sensor fault");
    usleep(1500000);
    check_limit("recovering", 500000, 500000, 1);
    check_limit("recovered", 1000000, 1000000, 60);
    if (set(POLICY "scaling_max_freq", "1200000")) finish("cannot restore cap");
    check_limit("restored", 1200000, 1200000, 10);
    if (set(POLICY "scaling_governor", "powersave")) finish("cannot idle before watchdog");
    if (mount("devtmpfs", "/dev", "devtmpfs", 0, NULL)) finish("devtmpfs unavailable");
    int fd = open("/dev/watchdog0", O_WRONLY);
    int timeout = 4;
    if (fd < 0 || ioctl(fd, WDIOC_SETTIMEOUT, &timeout) || timeout != 4 ||
        ioctl(fd, WDIOC_KEEPALIVE, 0)) finish("watchdog unavailable");
    printf("DVFS thermal PASS watchdog armed 4s\n");
    sleep(7);
    finish("watchdog failed to reset");
}

static void mailbox_irqs(const char *cpu) {
    FILE *file = fopen("/proc/interrupts", "r");
    if (!file) finish("interrupts unavailable");
    char line[512];
    int found = 0;
    while (fgets(line, sizeof(line), file)) {
        int irq;
        if (strstr(line, "arm-pmu")) {
            printf("DVFS PMU unexpected %s", line);
            finish("expected counting-only PMU");
        }
        if (!strstr(line, "platform_mhu_link") || sscanf(line, "%d:", &irq) != 1) continue;
        char path[96];
        snprintf(path, sizeof(path), "/proc/irq/%d/smp_affinity_list", irq);
        if (cpu && set(path, cpu)) finish("cannot route mailbox IRQ");
        snprintf(path, sizeof(path), "/proc/irq/%d/effective_affinity_list", irq);
        int target = number(path);
        printf("DVFS mailbox cpu=%d counts=%s", target, line);
        if (cpu && target != atoi(cpu)) finish("mailbox IRQ routing mismatch");
        found++;
    }
    fclose(file);
    if (found != 2) finish("unexpected mailbox IRQ count");
}

static void load(int cpu) {
    cpu_set_t mask;
    CPU_ZERO(&mask);
    CPU_SET(cpu, &mask);
    if (sched_setaffinity(0, sizeof(mask), &mask)) _exit(2);
    if (setpriority(PRIO_PROCESS, 0, 10)) _exit(4);
    alarm(15);
    volatile uint32_t seed = 1;
    for (;;) {
        uint32_t x = seed;
        for (int i = 0; i < 100000; i++) x = x * 1664525U + 1013904223U;
        if (x != EXPECTED) _exit(3);
        progress->passes[cpu]++;
        if (nanoseconds() >= progress->deadline) _exit(5);
    }
}

static uint64_t read_cycles(int cpu, uint64_t *timestamp) {
    uint64_t count;
    uint64_t before = nanoseconds();
    if (read(cycles[cpu], &count, sizeof(count)) != sizeof(count)) finish("PMU read failed");
    *timestamp = (before + nanoseconds()) / 2;
    return count;
}

static void check_clocks(int target, int elapsed, int temp) {
    uint64_t count[CORES], before[CORES];
    int pmu[CORES];
    int cur = number(POLICY "scaling_cur_freq");
    for (int i = 0; i < CORES; i++) count[i] = read_cycles(i, &before[i]);
    usleep(150000);
    for (int i = 0; i < CORES; i++) {
        uint64_t after;
        uint64_t end = read_cycles(i, &after);
        if (end <= count[i] || after <= before[i]) finish("invalid PMU sample");
        pmu[i] = (end - count[i]) * 1000000ULL / (after - before[i]);
    }
    printf("DVFS %ds target=%d cur=%d pmu_khz=%d,%d,%d,%d temp_mC=%d\n",
           elapsed, target, cur, pmu[0], pmu[1], pmu[2], pmu[3], temp);
    for (int i = 0; i < CORES; i++) {
        if (cur != target || abs(pmu[i] - target) > target / 100)
            finish("hardware clock mismatch");
    }
}

static void measure(const char *cap, int seconds) {
    int khz = atoi(cap);
    int peak = get_temp();
    if (set(POLICY "scaling_max_freq", cap)) finish("cannot select target");
    usleep(100000);
    check_pwm(khz);
    uint32_t previous[CORES];
    for (int i = 0; i < CORES; i++) previous[i] = progress->passes[i];
    uint64_t start = nanoseconds();
    for (int tick = 0; tick < seconds * 2; tick++) {
        int temp = get_temp();
        if (temp > peak) peak = temp;
        progress->deadline = nanoseconds() + 3000000000ULL;
        if (tick % 2 == 0) {
            check_clocks(khz, tick / 2, temp);
            usleep(350000);
        } else {
            usleep(500000);
        }
        for (int i = 0; i < CORES; i++) {
            int status = 0;
            if (waitpid(worker[i], &status, WNOHANG) != 0) {
                printf("DVFS worker=%d status=%d\n", i, status);
                worker[i] = 0;
                finish("worker error");
            }
            uint32_t passes = progress->passes[i];
            if (passes == previous[i]) finish("worker stalled");
            previous[i] = passes;
        }
    }
    printf("DVFS PASS %d kHz peak_mC=%d elapsed_ms=%llu totals=%u,%u,%u,%u\n",
           khz, peak, (unsigned long long)((nanoseconds() - start) / 1000000),
           previous[0], previous[1], previous[2], previous[3]);
}

static void check_table(int maximum) {
    static const int rates[] = {100000, 250000, 500000, 667000, 1000000, 1200000,
                                1296000, 1416000, 1488000};
    FILE *file = fopen(POLICY "scaling_available_frequencies", "r");
    if (!file) finish("missing SCPI rates");
    int actual;
    for (unsigned i = 0; i < sizeof(rates) / sizeof(*rates); i++) {
        if (fscanf(file, "%d", &actual) != 1 || actual != rates[i])
            finish("unexpected SCPI frequency table");
        printf("DVFS OPP %d kHz\n", actual);
        if (actual == maximum) break;
    }
    if (actual != maximum || fscanf(file, "%d", &actual) != EOF) finish("unexpected SCPI count");
    fclose(file);
}

int main(void) {
    if (getpid() != 1) return 1;
    setbuf(stdout, NULL);
    mkdir("/sys", 0755);
    mkdir("/proc", 0755);
    mount("proc", "/proc", "proc", 0, NULL);
    mount("sysfs", "/sys", "sysfs", 0, NULL);
    sleep(1);
    int max = number(POLICY "cpuinfo_max_freq");
    printf("DVFS RAM ONLY max_khz=%d current=%d\n", max, number(POLICY "scaling_cur_freq"));
    glob_t sensors = {0};
    if (glob("/sys/class/hwmon/hwmon*/temp1_input", 0, NULL, &sensors) || sensors.gl_pathc != 1)
        finish("sensor unavailable");
    snprintf(temperature, sizeof(temperature), "%s", sensors.gl_pathv[0]);
    globfree(&sensors);
    if (max != 1200000 && (max < 1296000 || max > 1488000 || max % 24000))
        finish("unexpected maximum");
    const char *top = getenv("s1_bl301_top");
    if (top) {
        if (atoi(top) != max / 1000) finish("BL301 profile mismatch");
        check_table(max);
    }
    if (getenv("s1_thermal_test")) {
        if (!top && max != 1200000) finish("thermal test requires matched cooling maps");
        thermal_test();
    }
    sleep(10);
    const char *cpu = getenv("s1_mhu_cpu");
    if (cpu && (strlen(cpu) != 1 || *cpu < '0' || *cpu >= '0' + CORES))
        finish("invalid mailbox CPU");
    mailbox_irqs(cpu);
    if (number(POLICY "scaling_cur_freq") != 100000) finish("unexpected idle clock");
    check_pwm(100000);
    for (int i = 0; i < 5; i++) {
        if (get_temp() >= 50000) finish("preflight");
        usleep(200000);
    }
    if (access("/audio.sh", X_OK) == 0) {
        if (mount("devtmpfs", "/dev", "devtmpfs", 0, NULL)) finish("devtmpfs unavailable");
        if (system("/audio.sh")) finish("audio test failed");
        mailbox_irqs(NULL);
        finish("OK");
    }
    struct perf_event_attr attr = {
        .type = PERF_TYPE_HARDWARE, .size = sizeof(attr),
        .config = PERF_COUNT_HW_CPU_CYCLES, .pinned = 1,
    };
    progress = mmap(NULL, sizeof(*progress), PROT_READ | PROT_WRITE,
                    MAP_SHARED | MAP_ANONYMOUS, -1, 0);
    if (progress == MAP_FAILED) finish("cannot allocate counters");
    for (int i = 0; i < CORES; i++) {
        cycles[i] = syscall(SYS_perf_event_open, &attr, -1, i, -1, 0);
        if (cycles[i] < 0) finish("PMU unavailable");
    }
    mailbox_irqs(NULL);
    puts("DVFS PMU counting only, no overflow IRQs");
    if (set(POLICY "scaling_max_freq", "1200000") ||
        set(POLICY "scaling_governor", "performance")) finish("cannot enable performance");
    progress->deadline = nanoseconds() + 3000000000ULL;
    for (int i = 0; i < CORES; i++) {
        worker[i] = fork();
        if (worker[i] < 0) finish("fork failed");
        if (worker[i] == 0) load(i);
    }
    measure("1200000", 1);
    if (max > 1200000) {
        if (top && max > 1296000) measure("1296000", 1);
        if (top && max > 1416000) measure("1416000", 1);
        char ceiling[16];
        snprintf(ceiling, sizeof(ceiling), "%d", max);
        measure(ceiling, top ? 2 : 3);
        measure("1200000", 1);
    }
    mailbox_irqs(NULL);
    finish("OK");
}
