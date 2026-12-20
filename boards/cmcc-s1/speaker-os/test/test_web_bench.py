# SPDX-License-Identifier: GPL-2.0-only
import unittest

from web_bench import FILES, web_measurements


class WebBenchTests(unittest.TestCase):
    def setUp(self):
        self.installed = {path: str(n) * 64 for n, path in enumerate(FILES)}
        self.candidate = {'kernel': '7.3.10-cmcc-s1', 'version': 'test'}
        lines = ['Linux version 7.3.10-cmcc-s1-virt (build)', 'cmcc_test=web-bench',
                 *(f'{sha}  {name}' for name, sha in self.installed.items()), 'S1-WEB version test']
        for n in range(1, 4):
            lines.append(f'S1-WEB {n} boot {10+n} 4 12500 2500 12600 6')
            lines.extend(f'S1-PUT {us}' for us in range(1, 102))
            lines.append(f'S1-WEB {n} loaded {10+n} 197 15000 5100 15100 6')
            lines.append(f'S1-WEB {n} settled {10+n} 198 {14800+n} 5090 15100 6')
        self.trace = '\n'.join([*lines, 'S1-WEB complete', 'CMCC_S1_OS_OK'])

    def test_repeated_web_requests(self):
        self.assertEqual(web_measurements(self.trace, self.installed, self.candidate),
                         dict(samples=303, p50Us=51, p95Us=96, maxUs=101, cpuTicks=193,
                              bootPssKiB=12500, loadedPssKiB=15000, settledPssKiB=14802))

    def test_wrong_image_failed_request_or_restart(self):
        for old, new in [('S1-PUT 12', ''), ('S1-WEB 1 loaded 11', 'S1-WEB 1 loaded 20'),
                         ('S1-WEB 1 boot 11 4', 'S1-WEB 1 boot 11 404'), ('settled 11 198', 'settled 11 42'),
                         ('test\n', 'other\n'), ('0'*64, 'f'*64), ('CMCC_S1_OS_OK', 'Kernel panic')]:
            with self.subTest(old=old), self.assertRaises(ValueError):
                web_measurements(self.trace.replace(old, new, 1), self.installed, self.candidate)
