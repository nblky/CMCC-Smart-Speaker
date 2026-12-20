# SPDX-License-Identifier: GPL-2.0-only
import gzip
import struct
import unittest

from kernel_pair import describe, sample
from ram_pair import TASKS


class KernelPairTests(unittest.TestCase):
    def image(self, suffix):
        raw = bytearray(4096)
        struct.pack_into('<Q', raw, 16, 65536)
        raw[56:60] = b'ARMd'
        prefix = b'Linux version 7.3.10-cmcc-s1' + suffix + b' (build@vm) '
        return raw + prefix + b'# SMP PREEMPT \x00' + prefix + b'#1 SMP PREEMPT Sun Dec 20 2026\n'

    def test_uses_effective_image_size_and_numbered_banner(self):
        raw = self.image(b'-virt')
        result = describe(raw, 'virt', '7.3.10-cmcc-s1')
        self.assertEqual(result['imageSize'], 65536)
        self.assertEqual(result['unpacked'], len(raw))
        self.assertIn('#1 SMP', result['banner'])
        with self.assertRaisesRegex(ValueError, 'banner'):
            describe(raw, 'virt', '7.3.9-cmcc-s1')
        for offset, patch in [(56, b'BAD!'), (16, struct.pack('<Q', 1024))]:
            bad = raw.copy()
            bad[offset:offset+len(patch)] = patch
            with self.assertRaisesRegex(ValueError, 'Image size'):
                describe(bad, 'virt', '7.3.10-cmcc-s1')

    def test_only_measures_packed_board_payload(self):
        raw = self.image(b'-trial')
        payload = gzip.compress(raw)
        header = bytearray(2048)
        struct.pack_into('<8sI', header, 0, b'ANDROID!', len(payload))
        struct.pack_into('<I', header, 36, 2048)
        data = header + payload + b'ramdisk and dtb'
        result = describe(data, 'trial', '7.3.10-cmcc-s1')
        self.assertEqual((result['bytes'], result['unpacked']), (len(payload), len(raw)))
        for bad, variant in [(data[:-100], 'trial'), (data, 'board'), (b'BROKEN!!' + data[8:], 'trial')]:
            with self.assertRaises(ValueError):
                describe(bad, variant, '7.3.10-cmcc-s1')

    def test_rejects_crossed_builds_and_incomplete_memory_lines(self):
        banner = 'Linux version 7.3.10-cmcc-s1-virt (build@vm) #1 SMP PREEMPT Sun Dec 20 2026'
        text = ('[    0.000000] ' + banner + '\ncmcc_steady=1\n'
                'Memory: 212456K/262144K available (6272K kernel code, 702K rwdata, 1752K rodata, '
                '448K init, 237K bss, 48040K reserved, 0K cma-reserved)\n')
        for n in range(13):
            text += f'S1-STEADY {n} MemAvailable:96000 AnonPages:20000 Cached:80000 Slab:6500\n'
            text += ''.join(f'S1-PSS {n} {name} 2000\n' for name in TASKS)
        self.assertEqual(sample(text, banner)['kernelSectionsKiB'], 8963)
        for bad in (text.replace('build@vm', 'another@vm'), text.replace('262144K', '229376K'),
                    text.replace('702K rwdata, ', ''), text + text):
            with self.assertRaises(ValueError):
                sample(bad, banner)


if __name__ == '__main__':
    unittest.main()
