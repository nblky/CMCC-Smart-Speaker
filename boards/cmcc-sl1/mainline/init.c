// SPDX-License-Identifier: GPL-2.0-only
#define _GNU_SOURCE
#include <dirent.h>
#include <errno.h>
#include <fcntl.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/mount.h>
#include <sys/stat.h>
#include <sys/utsname.h>
#include <unistd.h>

#ifdef LS_TOP2_PROBE
#define PROBE_ID "LS_TOP2"
#define GADGET_NAME "ls-top2"
#define USB_MANUFACTURER "LS-TOP2 development"
#define USB_PRODUCT "LS-TOP2 Linux 7.3 probe"
#define USB_SERIAL "LS-TOP2-PROBE"
#else
#define PROBE_ID "CMCC_SL1"
#define GADGET_NAME "cmcc-sl1"
#define USB_MANUFACTURER "CMCC SL1 development"
#define USB_PRODUCT "CMCC SL1 mainline boot probe"
#define USB_SERIAL "CMCC-SL1-USB1"
#endif
#define GADGET_PATH "/sys/kernel/config/usb_gadget/" GADGET_NAME

#ifdef LS_TOP2_PROBE
static long memory_total_kib(void)
{
    FILE *info = fopen("/proc/meminfo", "r");
    long total = -1;
    if (info) {
        if (fscanf(info, "MemTotal: %ld kB", &total) != 1) total = -1;
        fclose(info);
    }
    return total;
}
#endif

static void fail(const char *what)
{
    perror(what);
    for (;;) pause();
}

static void dir(const char *path)
{
    if (mkdir(path, 0755) && errno != EEXIST) fail(path);
}

static void put(const char *path, const char *value)
{
    int fd = open(path, O_WRONLY);
    size_t n = strlen(value);
    if (fd < 0 || write(fd, value, n) != (ssize_t)n) fail(path);
    close(fd);
}

static void filesystem(const char *type, const char *path)
{
    if (mount(type, path, type, 0, NULL) && errno != EBUSY) fail(path);
}

static void wait_for_controller(char *name, size_t size)
{
    for (;;) {
        DIR *d = opendir("/sys/class/udc");
        if (d) {
            struct dirent *entry;
            while ((entry = readdir(d))) {
                if (entry->d_name[0] != '.') {
                    snprintf(name, size, "%s", entry->d_name);
                    closedir(d);
                    return;
                }
            }
            closedir(d);
        }
        sleep(1);
    }
}

int main(void)
{
    struct utsname uts;
    char board[128] = "unknown", udc[256], line[512];
    filesystem("devtmpfs", "/dev");
    filesystem("proc", "/proc");
    filesystem("sysfs", "/sys");
    int model = open("/proc/device-tree/model", O_RDONLY);
    if (model >= 0) {
        ssize_t n = read(model, board, sizeof(board)-1);
        if (n > 0) board[n] = 0;
        close(model);
    }
    if (uname(&uts)) fail("uname");
#ifdef LS_TOP2_PROBE
    snprintf(line, sizeof(line),
             PROBE_ID "_INIT_OK kernel=%s board=%s pid=%ld cpus=%ld mem_kib=%ld\r\n",
             uts.release, board, (long)getpid(), sysconf(_SC_NPROCESSORS_ONLN),
             memory_total_kib());
#else
    snprintf(line, sizeof(line), PROBE_ID "_INIT_OK kernel=%s board=%s pid=%ld\r\n",
             uts.release, board, (long)getpid());
#endif
    fputs(line, stdout);
    fflush(stdout);

    dir("/sys/kernel/config");
    filesystem("configfs", "/sys/kernel/config");
    const char *path = GADGET_PATH;
    dir(path);
    if (chdir(path)) fail(path);
    put("idVendor", "0x1d6b");
    put("idProduct", "0x0104");
    dir("strings/0x409");
    put("strings/0x409/manufacturer", USB_MANUFACTURER);
    put("strings/0x409/product", USB_PRODUCT);
    put("strings/0x409/serialnumber", USB_SERIAL);
    dir("configs/c.1");
    dir("functions/acm.usb0");
    if (symlink(GADGET_PATH "/functions/acm.usb0", "configs/c.1/acm.usb0")) fail("link acm");
    puts(PROBE_ID "_ACM_CONFIGURED");
    fflush(stdout);
    wait_for_controller(udc, sizeof(udc));
    put("UDC", udc);
    for (;;) {
        int fd = open("/dev/ttyGS0", O_WRONLY | O_NOCTTY | O_NONBLOCK);
        if (fd >= 0) {
            (void)write(fd, line, strlen(line));
            close(fd);
        }
        sleep(2);
    }
}
