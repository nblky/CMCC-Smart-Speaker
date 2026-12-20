# SPDX-License-Identifier: GPL-2.0-only
import unittest

from mixer_bench import measurements


class BenchTests(unittest.TestCase):
    def setUp(self):
        self.sha = 'a' * 64
        self.kernel = '7.3.10-cmcc-s1'
        trace = [f'Linux version {self.kernel}-virt (builder)', 'cmcc_test=mixer-bench',
                 f'{self.sha}  /usr/bin/cmcc-sserverd']
        for i in range(103):
            if 1 <= i <= 100:
                trace.extend(['S1-OS ALSA stereo sweep: 101/101 levels, 5151 us total socket time',
                              'S1-OS ALSA socket us: ' + ' '.join(map(str, range(1, 102)))])
            clock = i if i < 102 else 701
            trace.append(f'S1-BENCH {i} 23 {clock}.00 {clock*400} {min(i,100)} 7 450 44 460 2')
        self.log = '\n'.join([*trace, 'S1-BENCH idle done', 'CMCC_S1_OS_OK'])

    def test_complete_run(self):
        result = measurements(self.log, self.sha, self.kernel)
        self.assertEqual((result['samples'], result['p50Us'], result['p95Us'], result['maxUs']),
                         (10100, 51, 96, 101))
        self.assertEqual(result['idleSeconds'], 600)
        self.assertEqual(result['idleTicks'], 0)

    def test_invalid_sweep_restart_resource_or_idle_window(self):
        for old, new in [(self.sha, 'b'*64), ('5151 us', '5150 us'), ('701.00', '700.99'),
                         ('100 23 100.', '100 42 100.'), (' 450 44 460', ' 4250 44 5000'),
                         ('280400 100 7', '280400 100 9'), ('280400 100 7', '280400 900 7'),
                         ('CMCC_S1_OS_OK', 'Kernel panic')]:
            with self.subTest(old=old), self.assertRaises(ValueError):
                measurements(self.log.replace(old, new, 1), self.sha, self.kernel)
