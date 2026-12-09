// SPDX-License-Identifier: GPL-2.0-only
#include <fcntl.h>
#include <stdio.h>
#include <unistd.h>

int main(void)
{
    int log = open("/dev/kmsg", O_WRONLY);
    for (unsigned tick = 0; ; ++tick) {
        char message[96];
        int length = snprintf(message, sizeof(message), "<5>CMCC_SL1_USB_LOG pid=%ld tick=%u\n",
                              (long)getpid(), tick);
        if (log >= 0 && length > 0 && (size_t)length < sizeof(message))
            (void)write(log, message, (size_t)length);
        sleep(3);
    }
}
