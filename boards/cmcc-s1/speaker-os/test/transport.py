#!/usr/bin/env python3
# SPDX-License-Identifier: GPL-2.0-only
"""Exercise the installed USB libraries with the exact trial image and a RAM-only fake device."""
from contextlib import redirect_stdout
from importlib.metadata import version
import io
from pathlib import Path
import struct
import sys
from unittest.mock import patch

# The local USB management client has the same name as the PyUSB package.
if __name__ == '__main__':
    sys.path[0] = str(Path(__file__).resolve().parents[1])
import ram_boot
import usb.core
import usb.util


class MemoryDevice:
    idVendor, idProduct = ram_boot.UBOOT
    bus, port_numbers = 1, (4, 2)
    bEndpointAddress = 1

    def __init__(self, stage=b'\x00\x07\x00\x10', configured=True):
        self.stage, self.configured = stage, configured
        self.memory = {}
        self.reads = self.writes = self.configurations = 0
        self.commands = []

    def get_active_configuration(self):
        if not self.configured:
            raise usb.core.USBError('Configuration not set')
        return {(0, 0): [self]}

    def set_configuration(self):
        self.configured = True
        self.configurations += 1

    def ctrl_transfer(self, bmRequestType, bRequest, wValue, wIndex, data_or_wLength):
        if (bmRequestType, bRequest) == (0xc0, 0x20):
            return self.stage + bytes(4)
        if (bmRequestType, bRequest) == (0x40, 0x11):
            address, size, a, b = struct.unpack('<IIII', data_or_wLength)
            if a or b or wValue != 512 or size != wIndex * 512 or not 0 < size <= 65536:
                raise AssertionError('bad AXG write header')
            self.block = self.memory[address] = bytearray()
            return 16
        if (bmRequestType, bRequest) == (0xc0, 2) and data_or_wLength == 64:
            address = (wValue << 16) | wIndex
            offset = address & 0xffff
            self.reads += 1
            return self.memory[address - offset][offset:offset+64]
        if (bmRequestType, bRequest, wValue, wIndex) == (0x40, 0x30, 0, 1):
            self.commands.append(data_or_wLength)
            return len(data_or_wLength)
        raise AssertionError('unexpected USB request')

    def write(self, data, timeout):
        if len(data) != 512 or timeout <= 0:
            raise AssertionError('invalid USB block')
        self.writes += 1
        self.block.extend(data)
        return len(data)


def exercise(out):
    print('SIMULATED USB ONLY', 'PyUSB', version('pyusb'), 'pyamlboot', version('pyamlboot'))
    image, dtb = ram_boot.verify(out)
    loader = ram_boot.loader_type()
    with patch.object(usb.core, 'find', side_effect=AssertionError('must not reopen a USB device')), \
            patch.object(usb.util, 'dispose_resources') as dispose, redirect_stdout(io.StringIO()):
        for stage, port in [(b'\0\x07\0\x08', '1:4.2'), (b'\0\x07\0\x10', '1:4.1')]:
            wrong = MemoryDevice(stage, configured=False)
            try:
                ram_boot.load_device(loader, wrong, port, image, dtb)
            except ValueError:
                pass
            else:
                raise AssertionError('wrong target accepted')
            dispose.assert_called_once_with(wrong)
            dispose.reset_mock()
            if wrong.memory or wrong.commands or wrong.configurations:
                raise AssertionError('changed an unverified target')
        target = MemoryDevice(configured=False)
        ram_boot.load_device(loader, target, '1:4.2', image, dtb)
        dispose.assert_called_once_with(target)
    expected = {}
    for base, data in ((0x01000000, dtb), (0x06000000, image)):
        padded = data + bytes(-len(data) % 512)
        for offset in range(0, len(padded), 65536):
            expected[base+offset] = padded[offset:offset+65536]
    size = sum(map(len, expected.values()))
    if (target.memory != expected or target.reads * 64 != size or target.writes * 512 != size or
            target.configurations != 1 or target.commands != ['bootm 06000000']):
        raise AssertionError('transfer, readback or boot confirmation mismatch')
    print(f'PASS simulated RAM transfer: {size} bytes, {target.writes} writes, {target.reads} reads, one boot command')


if __name__ == '__main__':
    exercise(Path(sys.argv[1]))
