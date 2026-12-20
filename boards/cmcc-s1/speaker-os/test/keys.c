// SPDX-License-Identifier: GPL-2.0-only
// QEMU only. Exercise the installed evdev reader through the kernel input layer.
#include <fcntl.h>
#include <linux/uinput.h>
#include <stdio.h>
#include <string.h>
#include <sys/stat.h>
#include <sys/utsname.h>
#include <unistd.h>

static int send_key(int fd, int code, int value) {
    const struct input_event events[] = {
        {.type = EV_KEY, .code = code, .value = value},
        {.type = EV_SYN, .code = SYN_REPORT},
    };
    return write(fd, events, sizeof(events)) == sizeof(events);
}

_Static_assert(sizeof(struct input_event) == 24 && EVIOCSCLOCKID == 0x400445a0 &&
               EVIOCGBIT(EV_KEY, 32) == 0x80204521, "ARM64 evdev ABI");
int main(int argc, char **argv) {
    struct utsname guest;
    if (uname(&guest) || !strstr(guest.release, "-cmcc-s1-virt")) return 2;
    int partial = argc == 2 && !strcmp(argv[1], "partial");
    alarm(120);
    int fd = open("/dev/uinput", O_WRONLY | O_CLOEXEC);
    struct uinput_setup setup = {.id.bustype = BUS_HOST, .name = "keys"};
    if (fd < 0 || ioctl(fd, UI_SET_EVBIT, EV_KEY) || ioctl(fd, UI_SET_KEYBIT, KEY_VOLUMEUP) ||
        ioctl(fd, UI_SET_KEYBIT, KEY_VOLUMEDOWN) || ioctl(fd, UI_SET_KEYBIT, KEY_MICMUTE) ||
        ioctl(fd, UI_SET_KEYBIT, KEY_PHONE) || (!partial && ioctl(fd, UI_SET_KEYBIT, KEY_PLAYPAUSE)) ||
        ioctl(fd, UI_DEV_SETUP, &setup) ||
        ioctl(fd, UI_DEV_CREATE) || mkfifo("/run/key-events", 0600)) {
        perror("virtual S1 volume key");
        return 3;
    }
    int commands = open("/run/key-events", O_RDWR | O_CLOEXEC);
    char input;
    while (read(commands, &input, 1) == 1) {
        if (input == 'q') return ioctl(fd, UI_DEV_DESTROY) ? 4 : 0;
        if (input == 'm' || input == 'M') {
            if (!send_key(fd, KEY_MICMUTE, input == 'm')) return 5;
        } else if (input == 'd' || input == 'D') {
            if (!send_key(fd, KEY_VOLUMEDOWN, input == 'd')) return 5;
        } else if (input < '0' || input > '2' || !send_key(fd, KEY_VOLUMEUP, input - '0')) return 5;
    }
    return 6;
}
