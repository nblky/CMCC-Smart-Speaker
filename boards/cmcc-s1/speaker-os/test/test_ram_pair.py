# SPDX-License-Identifier: GPL-2.0-only
import json
from pathlib import Path
import tempfile
import unittest

from ram_pair import baseline, sample, summarize, steady_sample, TASKS, ROOTFS


def record(version, sha):
    return dict(candidate=dict(kernel='7.3.10-cmcc-s1', version=version), sha256={ROOTFS: sha * 64},
                installed={'/usr/bin/cmcc-kws': sha * 64})


def log(version, sha, available):
    return (f'Linux version 7.3.10-cmcc-s1-virt test\ncmdline cmcc_test=ram\nMemory: 205000K/262144K available\n'
            f'S1-GUEST-API v1/device/runtime {{"firmware":"{version}"}}\n'
            f'S1-OS cmcc-kws Pss: 20000 kB VmRSS: 21000 kB RssAnon: 19000 kB Threads: 1 \n'
            f'S1-OS MemAvailable: {available} kB\n{sha * 64}  /usr/bin/cmcc-kws\nCMCC_S1_OS_OK\n')


class RamPairTests(unittest.TestCase):
    def test_steady_window_keeps_all_tasks_and_rejects_gaps(self):
        text = 'cmcc_steady=1\n'
        for i in range(13):
            text += f'S1-STEADY {i} MemAvailable:{60000+i} AnonPages:600 Slab:700 Cached:800\n'
            for name in TASKS:
                text += f'S1-PSS {i} {name} 1000\n'
        self.assertEqual(steady_sample(text), dict(availableKiB=60010, totalPssKiB=5000, anonKiB=600,
                                                  slabKiB=700, cacheKiB=800))
        for bad in (text + text, text.replace('S1-STEADY 2', 'S1-STEADY 3'), text.replace(' 4 cmcc-web', ' 4 bad'),
                    text.replace('MemAvailable:', 'Slab:'), text.replace('cmcc_steady=1', '')):
            with self.assertRaises(ValueError):
                steady_sample(bad)

    def test_satellite_sample_requires_one_consistent_process(self):
        reference = dict(baseline(record('new', 'b')), includeSatellite=True)
        text = log('new', 'b', 63000)
        voice = 'S1-OS linux-voice-ass Pss: 16500 kB VmRSS:\t 18000 kB RssAnon: 4300 kB Threads: 8 \n'
        self.assertEqual(sample(text + voice, reference)['voicePssKiB'], 16500)
        for row in ('', voice * 2, voice.replace('16500', '18500'), voice.replace('4300', '0'),
                    voice.replace('Threads: 8', 'Threads: 0')):
            with self.subTest(row=row), self.assertRaises(ValueError):
                sample(text + row, reference)

    def test_median_and_image_binding(self):
        with tempfile.TemporaryDirectory() as directory:
            logs = Path(directory)
            (logs / 'ram-prior.json').write_text(json.dumps(baseline(record('old', 'a'))))
            for label, name, sha in [('previous', 'old', 'a'), ('current', 'new', 'b')]:
                for i, free in enumerate((51000, 73000, 61000), 1):
                    (logs / f'pair-ram-{label}-{i}.log').write_text(log(name, sha, free))
            current = record('new', 'b')
            self.assertEqual(summarize(logs, current)['current']['median']['availableKiB'], 61000)
            (logs / 'pair-ram-current-2.log').write_text(log('new', 'a', 63000))
            with self.assertRaises(ValueError):
                summarize(logs, current)

    def test_reject_wrong_guest_and_ambiguous_samples(self):
        good = log('new', 'b', 63000)
        for bad in (good + good, good.replace('K/262144K', 'K/229376K'), good.replace('new', 'old'),
                    good.replace('Threads: 1', 'Threads: 2'), good.replace('63000', '0'),
                    good.replace('cmcc_test=ram', 'cmcc_test=trial'), good + 'oom-kill:'):
            with self.assertRaises(ValueError):
                sample(bad, baseline(record('new', 'b')))
