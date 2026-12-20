# SPDX-License-Identifier: GPL-2.0-only
"""Exercise trial-only boot guards and block verification without USB or UART."""
from contextlib import redirect_stdout
import io
from pathlib import Path
import sys
from types import SimpleNamespace
import unittest
from unittest.mock import patch

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))
import ram_boot


def device(vid=0x1b8e, pid=0xc003, port=(3, 1)):
    return SimpleNamespace(idVendor=vid, idProduct=pid, bus=2, port_numbers=port, product='CMCC-S1')


class MemoryTransport:
    def __init__(self):
        self.dev = device()
        self.stage = '\0\x07\0\x10'
        self.writes = {}
        self.commands = []
        self.corrupt = False

    def identify(self):
        return self.stage

    def writeLargeMemory(self, address, block, size):
        if size != 512 or len(block) % 512:
            raise AssertionError('unaligned transfer')
        self.writes[address] = block

    def readSimpleMemory(self, address, size):
        start = address & ~0xffff
        if self.corrupt and start >= 0x06000000:
            return b'X' * size
        pos = address - start
        return self.writes[start][pos:pos + size]

    def tplCommand(self, mode, command):
        self.commands.append((mode, command))


class TrialBootTests(unittest.TestCase):
    def test_requires_unique_running_s1(self):
        s1 = device(0x1d6b, 0x0105)
        self.assertEqual(ram_boot.locate([s1]), '2:3.1')
        other = device(0x1d6b, 0x0104)
        other.product = 'other'
        for devices in ([], [other], [s1, s1], [device()], [s1, device()]):
            with self.assertRaises(ValueError):
                ram_boot.locate(devices)

    def test_usb_reenumeration(self):
        target = device()
        self.assertIs(ram_boot.wait_for_loader(lambda: [target], '2:3.1'), target)
        for devices in ([device(port=(1,))], [device(), device()]):
            with self.assertRaises(ValueError):
                ram_boot.wait_for_loader(lambda: devices, '2:3.1')
        with self.assertRaises(TimeoutError):
            ram_boot.wait_for_loader(lambda: [], '2:3.1', 0)

    def test_wrong_port_or_stage_never_writes(self):
        soc = MemoryTransport()
        with self.assertRaises(ValueError):
            ram_boot.boot(soc, '2:3.2', bytes(4096), b'dtb')
        soc.stage = '\0\x07\0\x08'
        with self.assertRaises(ValueError):
            ram_boot.boot(soc, '2:3.1', bytes(4096), b'dtb', lambda: self.fail('wrong stage configured'))
        self.assertFalse(soc.writes or soc.commands)

    def test_verify_all_blocks_before_boot(self):
        soc = MemoryTransport()
        image = b'A' * 65536 + b'B' * 2048
        with redirect_stdout(io.StringIO()):
            ram_boot.boot(soc, '2:3.1', image, b'dtb')
        self.assertEqual(soc.writes, {0x01000000: b'dtb' + bytes(509), 0x06000000: image[:65536],
                                      0x06010000: image[65536:]})
        self.assertEqual(soc.commands, [(1, 'bootm 06000000')])

    def test_bad_readback_never_boots(self):
        soc = MemoryTransport()
        soc.corrupt = True
        with patch('time.sleep'), redirect_stdout(io.StringIO()), self.assertRaisesRegex(RuntimeError, 'verification failed'):
            ram_boot.boot(soc, '2:3.1', bytes(4096), b'dtb')
        self.assertFalse(soc.commands)


if __name__ == '__main__':
    unittest.main()
