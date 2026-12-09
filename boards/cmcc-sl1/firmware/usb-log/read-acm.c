// SPDX-License-Identifier: GPL-2.0-only
// QEMU host-side reader. Open before the gadget has asserted carrier detect.
#include <fcntl.h>
#include <stdio.h>
#include <termios.h>
#include <unistd.h>

int main(void)
{
    int fd = open("/dev/ttyACM0", O_RDWR | O_NOCTTY | O_NONBLOCK);
    struct termios attr;
    if (fd < 0 || tcgetattr(fd, &attr) < 0) {
        perror("open ttyACM0");
        return 1;
    }
    cfmakeraw(&attr);
    attr.c_cflag |= CLOCAL | CREAD;
    if (tcsetattr(fd, TCSANOW, &attr) < 0 || fcntl(fd, F_SETFL, 0) < 0) {
        perror("configure ttyACM0");
        return 1;
    }
    FILE *usb = fdopen(fd, "r");
    if (!usb) return 1;
    char line[2048];
    while (fgets(line, sizeof(line), usb)) {
        printf("USB-RX %s", line);
        fflush(stdout);
    }
    return ferror(usb) ? 1 : 0;
}
