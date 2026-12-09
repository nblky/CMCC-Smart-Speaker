// SPDX-License-Identifier: GPL-2.0-or-later
/* SRAM-only, full-speed EP0 diagnostic for the MT8516 MUSB peripheral.
 * bcdDevice 1.01, 1.02, 1.03 identify the three snapshots on the host.
 * Register layout and PHY bits follow U-Boot's mt85xx MUSB glue.
 */
#include <stdint.h>

#define USB(off) (*(volatile uint8_t *)(uintptr_t)(0x11100000u + (off)))
#define USB16(off) (*(volatile uint16_t *)(uintptr_t)(0x11100000u + (off)))
#define REG32(addr) (*(volatile uint32_t *)(uintptr_t)(addr))
#define PHY(off) USB(0x10800u + (off))
#define CSR0 USB16(0x12)
#define FIFO0 USB(0x20)
#define RX_READY 0x01
#define TX_READY 0x02
#define DATA_END 0x08
#define SERVICED_RX 0x40

#ifdef CMCC_SPL_USB_CHECKPOINTS
static const uint8_t configuration[] = {
    9, 2, 18, 0, 1, 1, 0, 0x80, 50,
    9, 4, 0, 0, 0, 0xff, 0, 0, 0
};

static void setup_packet(unsigned stage, int *address, uint8_t *configured)
{
    uint8_t packet[8];
    uint8_t device[] = {18, 1, 0x10, 0x01, 0, 0, 0, 64,
                        0x6b, 0x1d, 0x04, 0x01, stage, 1, 0, 0, 0, 1};
    uint8_t status[2] = {0, 0};
    const uint8_t *data = 0;
    unsigned size = 0;
    if (USB16(0x18) != sizeof(packet))
        goto stall;
    for (unsigned i = 0; i < sizeof(packet); i++)
        packet[i] = FIFO0;
    unsigned value = packet[2] | (packet[3] << 8);
    unsigned length = packet[6] | (packet[7] << 8);
    if (packet[0] == 0x80 && packet[1] == 6 && value == 0x100) {
        data = device;
        size = sizeof(device);
    } else if (packet[0] == 0x80 && packet[1] == 6 && value == 0x200) {
        data = configuration;
        size = sizeof(configuration);
    } else if (packet[0] == 0 && packet[1] == 5 && !length && value < 128) {
        *address = value;
    } else if (packet[0] == 0 && packet[1] == 9 && !length && value <= 1) {
        *configured = value;
    } else if (packet[0] == 0x80 && packet[1] == 8) {
        data = configured;
        size = 1;
    } else if (packet[0] == 0x80 && packet[1] == 0) {
        data = status;
        size = 2;
    } else {
        goto stall;
    }
    if (data && length) {
        /* EP0 shares its FIFO. Release the received SETUP before the reply. */
        CSR0 = SERVICED_RX;
        for (unsigned i = 0; CSR0 & RX_READY; i++) {
            if (i == 4096) return;
        }
        for (unsigned i = 0; i < size && i < length; i++)
            FIFO0 = data[i];
        __asm__ volatile("dsb sy" ::: "memory");
        CSR0 = TX_READY | DATA_END;
    } else {
        CSR0 = SERVICED_RX | DATA_END;
    }
    return;
stall:
    CSR0 = SERVICED_RX | 0x20;
}

static void poll_setup(unsigned stage, int *address, uint8_t *configured)
{
    uint8_t events = USB(0x0a);
    if (events) USB(0x0a) = events;
    if (events & 4) {
        USB(0) = 0;
        *address = -1;
        *configured = 0;
    }
    uint16_t tx = USB16(0x02);
    if (tx) USB16(0x02) = tx;
    if ((tx & 1) && *address >= 0 && !(CSR0 & DATA_END)) {
        USB(0) = *address;
        *address = -1;
    }
    if (CSR0 & 4) CSR0 = 0;
    if (CSR0 & 0x10) CSR0 = 0x80;
    if (CSR0 & RX_READY) setup_packet(stage, address, configured);
}

#endif

/* Also bound the wait if GPT stops. */
static void window(unsigned milliseconds, unsigned stage)
{
    uint32_t start = REG32(0x10008028);
#ifdef CMCC_SPL_USB_CHECKPOINTS
    int address = -1;
    uint8_t configured = 0;
#else
    (void)stage;
#endif
    for (unsigned i = 0; i < 20000000; i++) {
        if (REG32(0x10008028) - start >= 13000u * milliseconds) break;
#ifdef CMCC_SPL_USB_CHECKPOINTS
        if (stage) poll_setup(stage, &address, &configured);
#endif
    }
}

void prepare_usb_stage(unsigned stage)
{
    if (stage == 1) {
        REG32(0x10008020) = 2;
        REG32(0x10008024) = 0;
        REG32(0x1000802c) = 0;
        REG32(0x10008020) = 0x31;
        REG32(0x1000009c) = (1u << 31) | (1u << 24);
        REG32(0x10000084) = 1u << 13;
    }
    USB(1) = 0;
    PHY(0x6b) &= ~4;
    PHY(0x6e) &= ~1;
    PHY(0x21) &= ~3;
    PHY(0x68) &= ~0xf4;
    PHY(0x69) &= ~0x3c;
    PHY(0x6a) &= ~0xbe;
    PHY(0x1a) = (PHY(0x1a) & ~0x80) | 0x10;
    PHY(0x22) = (PHY(0x22) & ~3) | 4;
    PHY(0x20) |= 0x10;
    PHY(0) |= 0x20;
    window(800, 0);
    PHY(0x6c) = (PHY(0x6c) & ~0x10) | 0x2e;
    PHY(0x6d) |= 0x3e;
    USB(0x0f) = 0;
    USB16(0x06) = 1;
    USB(0x0b) = 0xf7;
    USB(0x0e) = 0;
    USB(0) = 0;
#ifdef CMCC_SPL_USB_CHECKPOINTS
    USB(1) = 0x40;
    window(3500, stage);
    USB(1) = 0;
#endif
}
