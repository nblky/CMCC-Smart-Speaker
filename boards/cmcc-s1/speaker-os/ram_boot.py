#!/usr/bin/env python3
# SPDX-License-Identifier: GPL-2.0-only
"""CMCC-S1 trial loader. No serial access, flash commands or automatic reboot."""
import argparse
from pathlib import Path
import sys
import time

HERE = Path(__file__).resolve().parent
# Keep test/usb.py off the import path when loading the PyUSB package.
sys.path[:0] = [str(HERE / 'test'), str(HERE.parent / 'dvfs')]
try:
    from trial import verify
    from bench import transfer
finally:
    del sys.path[:2]

GADGETS = {(0x1d6b, 0x0104), (0x1d6b, 0x0105)}
UBOOT = (0x1b8e, 0xc003)


def location(device):
    if not device.bus or not device.port_numbers:
        raise ValueError('USB backend does not expose a physical path')
    return f'{device.bus}:' + '.'.join(map(str, device.port_numbers))


def locate(devices):
    if any((dev.idVendor, dev.idProduct) == UBOOT for dev in devices):
        raise ValueError('An Amlogic boot session is already active')
    speakers = [dev for dev in devices if (dev.idVendor, dev.idProduct) in GADGETS and dev.product == 'CMCC-S1']
    if len(speakers) != 1:
        raise ValueError('Expected exactly one running CMCC-S1 USB management device')
    return location(speakers[0])


def wait_for_loader(scan, port, seconds=90):
    deadline = time.monotonic() + seconds
    while time.monotonic() < deadline:
        devices = scan()
        loaders = [dev for dev in devices if (dev.idVendor, dev.idProduct) == UBOOT]
        if loaders:
            if len(loaders) != 1 or location(loaders[0]) != port:
                raise ValueError('Amlogic loader count or physical port changed')
            return loaders[0]
        time.sleep(.2)
    raise TimeoutError('S1 did not switch to U-Boot USB mode')


def boot(soc, port, image, dtb, prepare=None):
    if location(soc.dev) != port or (soc.dev.idVendor, soc.dev.idProduct) != UBOOT:
        raise ValueError('Unexpected USB target')
    if not soc.identify().encode('latin1').startswith(bytes.fromhex('00070010')):
        raise ValueError('Expected AXG U-Boot USB stage')
    if not 2048 < len(image) <= 48 << 20 or not 0 < len(dtb) <= 0x40000:
        raise ValueError('RAM transfer outside S1 load windows')
    if prepare:
        prepare()
    print('AXG U-Boot USB ready on the verified port. Keep UART passive during RAM transfer.', flush=True)
    # Use the existing S1 transport's 64-byte readback of every RAM block.
    transfer(soc, 0x01000000, dtb)
    transfer(soc, 0x06000000, image)
    print('RAM verified. Sending bootm once. Check UART and run speaker-os-usb-trial after startup.', flush=True)
    soc.tplCommand(1, 'bootm 06000000')


def loader_type():
    from pyamlboot.pyamlboot import AmlogicSoC

    class SelectedLoader(AmlogicSoC):
        # pyamlboot 1.0.0's constructor does another VID/PID-only search. Use
        # the exact PyUSB handle we already matched by bus and physical port.
        def __init__(self, device):
            self.dev = device

    return SelectedLoader


def load_device(loader, device, port, image, dtb):
    import usb.core
    import usb.util

    def prepare():
        try:
            device.get_active_configuration()
        except usb.core.USBError as error:
            if error.strerror != 'Configuration not set':
                raise
            device.set_configuration()

    try:
        boot(loader(device), port, image, dtb, prepare)
    finally:
        usb.util.dispose_resources(device)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('out', type=Path)
    parser.add_argument('action', choices=('check', 'locate', 'load'))
    parser.add_argument('--usb', help='Physical USB bus:port[.port] reported by locate')
    args = parser.parse_args()
    if args.action == 'load' and not args.usb:
        parser.error('load requires --usb')
    image, dtb = verify(args.out)
    if args.action == 'check':
        return
    import usb.backend.libusb1
    import usb.core
    import usb.util
    backend = usb.backend.libusb1.get_backend()
    if backend is None and sys.platform == 'darwin':
        backend = usb.backend.libusb1.get_backend(find_library=lambda _: '/opt/homebrew/lib/libusb-1.0.dylib')
    if backend is None:
        raise ValueError('libusb-1.0 required')

    def scan():
        return list(usb.core.find(find_all=True, backend=backend,
                                  custom_match=lambda dev: (dev.idVendor, dev.idProduct) in GADGETS | {UBOOT}))

    devices = scan()
    try:
        port = locate(devices)
    finally:
        for device in devices:
            usb.util.dispose_resources(device)
    print('CMCC-S1 management USB path', port, flush=True)
    if args.action == 'locate':
        return
    if args.usb != port:
        raise ValueError('Unexpected management port')
    loader = loader_type()
    print('Waiting 90 seconds for S1 U-Boot USB on this same port. It may appear before the autoboot prompt.', flush=True)
    device = wait_for_loader(scan, port)
    load_device(loader, device, port, image, dtb)


if __name__ == '__main__':
    try:
        main()
    except (ImportError, OSError, RuntimeError, ValueError) as error:
        sys.exit(f'S1 trial stopped: {error}')
