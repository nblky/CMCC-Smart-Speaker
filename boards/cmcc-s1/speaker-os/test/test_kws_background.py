# SPDX-License-Identifier: GPL-2.0-only
import json
from pathlib import Path
import tempfile
import unittest

from kws_background import compare, compare_runtime, matched_detector, CONFIG, REQUIRED, GROUPS, LEVELS, MODEL_INPUTS


def fixture(current=True):
    inputs = {name: 'a' * 64 for name in REQUIRED}
    log = ''
    if current:
        inputs['/usr/bin/cmcc-kws'] = 'b' * 64
        inputs[CONFIG] = 'c' * 64
        log = 'KWS private file mappings: 3/3 ORT graphs\n'
    log += 'KWS inputs ' + json.dumps(inputs) + '\n'
    for index, (group, count) in enumerate(GROUPS.items()):
        row = dict(group=group, sha256=str(index) * 64, audioMs=1000, cpuTicks=1, ticksPerSecond=100,
                   negativeTrials=count, positive={k: '1' * 60 for k in LEVELS},
                   falseTriggers=[[0, 32, 1]], reelHits=index,
                   memoryKiB=dict(Threads=1, RssAnon=13, VmRSS=14, VmHWM=15))
        log += 'KWS background ' + json.dumps(row) + '\n'
    log += 'KWS commands ' + json.dumps(dict(sha256='3' * 64, positive=['0' * 60] * 4)) + '\n'
    return inputs, log


class BackgroundTests(unittest.TestCase):
    def test_previous_detector_on_candidate_graphs(self):
        with tempfile.TemporaryDirectory() as tmp:
            old, new = Path(tmp) / 'old', Path(tmp) / 'new'
            for root in (old, new):
                for name in REQUIRED | {CONFIG, '/' + MODEL_INPUTS}:
                    path = root / name[1:]
                    path.parent.mkdir(parents=True, exist_ok=True)
                    path.write_text('same' if name.endswith('.sha256') else root.name)
            for has_config in (True, False):
                if not has_config:
                    (old / CONFIG[1:]).unlink()
                with matched_detector(old, new) as tree:
                    self.assertEqual((tree / CONFIG[1:]).exists(), has_config)
                    for name in REQUIRED:
                        expected = 'new' if name.endswith(('.ort', 'libonnxruntime.so')) else 'old'
                        self.assertEqual((tree / name[1:]).read_text(), expected)
                        self.assertEqual((old / name[1:]).read_text(), 'old')
                self.assertFalse(tree.exists())
            (old / MODEL_INPUTS).write_text('different')
            with self.assertRaises(ValueError), matched_detector(old, new):
                self.fail('different ONNX sources')

    def test_recompute(self):
        installed, text = fixture()
        summary = compare(fixture(False)[1], text, installed)['current']
        self.assertEqual((summary['cpuMs'], summary['hits']['5'], summary['negativeHits']), (30, 180, 3))
        self.assertEqual(summary['reelHits'], [0, 1, 2])

    def test_runtime_replay_requires_same_individual_results(self):
        installed, text = fixture()
        key = '/usr/lib/libonnxruntime.so'
        old = installed[key]
        new = 'd' * 64
        text = text.replace('1' * 60, '01' * 30, 1)
        previous = f'ORT runtime 2048 bytes sha256={old}\n' + text
        current = f'ORT runtime 1024 bytes sha256={new}\n' + text.replace(
            json.dumps(installed), json.dumps({**installed, key: new}))
        installed[key] = new
        result = compare_runtime(previous, current, installed)
        self.assertEqual(result['current']['runtimeBytes'], 1024)
        self.assertEqual(result['previous']['peakRssKiB'], 15)
        for bad in (previous, current.replace('01' * 30, '10' * 30, 1),
                    current.replace('[0, 32, 1]', '[0, 64, 1]', 1),
                    current.replace('"reelHits": 0', '"reelHits": 1'),
                    current.replace('"reelHits": 1', '"reelHits": 0'),
                    current.replace('0' * 60 + '\"', '1' * 60 + '\"', 1),
                    current.replace('c' * 64, 'e' * 64), current.replace('a' * 64, 'e' * 64),
                    current.replace('ORT runtime', 'missing'), current.replace(new, old, 1)):
            with self.assertRaises(ValueError):
                compare_runtime(previous, bad)
        with self.assertRaises(ValueError):
            compare_runtime(previous, current, {})

    def test_reject_skew_or_corruption(self):
        installed, text = fixture()
        prior = fixture(False)[1]
        for bad in (text + text, text.replace('KWS commands', 'commands'), text.replace('0' * 64, '4' * 64),
                    text.replace('1' * 60, '1' * 59), text.replace('[0, 32, 1]', '[0, 33, 1]'),
                    text.replace('"Threads": 1', '"Threads": 2'), text.replace('a' * 64, 'd' * 64)):
            with self.assertRaises(ValueError):
                compare(prior, bad, installed)
        with self.assertRaises(ValueError):
            compare(prior, text, {})


if __name__ == '__main__':
    unittest.main()
