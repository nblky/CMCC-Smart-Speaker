#!/usr/bin/env python3
# SPDX-License-Identifier: GPL-2.0-only
"""Compare two ARM64 KWS background logs with the same input samples."""
import argparse
from contextlib import contextmanager
import json
from pathlib import Path
import re
import shutil
import tempfile

LEVELS = ('clean', '20', '10', '5', '0')
GROUPS = {'clips': 520, 'holdout': 600, 'independent': 600}
REQUIRED = {'/usr/bin/cmcc-kws', '/usr/lib/libsherpa-onnx-c-api.so', '/usr/lib/libonnxruntime.so',
            *('/usr/share/cmcc-kws/' + name for name in ('encoder.int8.ort', 'joiner.int8.ort',
                                                        'decoder.ort', 'tokens.txt', 'keywords.txt'))}
CONFIG = '/usr/share/cmcc-kws/cpu.conf'
BASE = '/usr/share/cmcc-kws/base.txt'
MODEL_INPUTS = 'usr/share/licenses/cmcc-kws/model-inputs.sha256'


@contextmanager
def matched_detector(previous, current):
    """Pair the previous detector and its CPU settings with the candidate graphs and ORT."""
    # Separate ORT conversions of identical ONNX sources can give different bytes.
    # Never substitute graphs across different models or change the archived tree.
    sources = (current / MODEL_INPUTS).read_bytes()
    require(sources and sources == (previous / MODEL_INPUTS).read_bytes())
    with tempfile.TemporaryDirectory(prefix='kws-compare-', dir=current.parent) as directory:
        tree = Path(directory)
        for name in sorted(REQUIRED | {CONFIG, BASE}):
            origin = current if name.endswith('.ort') or name == '/usr/lib/libonnxruntime.so' else previous
            source = origin / name[1:]
            if name in (CONFIG, BASE) and not source.exists():
                continue
            target = tree / name[1:]
            target.parent.mkdir(parents=True, exist_ok=True)
            shutil.copy2(source, target)
        yield tree


def require(value):
    if not value:
        raise ValueError('malformed or inconsistent KWS background evidence')


def positive(value):
    return type(value) is int and value > 0


def hits(pattern):
    require(isinstance(pattern, str) and re.fullmatch('[01]{60}', pattern))
    return pattern.count('1')


def parse(text, *, runtime=False):
    rows = [line for line in text.splitlines() if line.startswith('KWS ')]
    require('Traceback' not in text and 'AssertionError' not in text)
    inputs, = [json.loads(line[11:]) for line in rows if line.startswith('KWS inputs ')]
    require(set(inputs) in (REQUIRED, REQUIRED | {CONFIG}, REQUIRED | {CONFIG, BASE}))
    require(all(re.fullmatch('[0-9a-f]{64}', value) for value in inputs.values()))
    require(text.count('KWS private file mappings: 3/3 ORT graphs') == int(CONFIG in inputs))
    groups = [json.loads(line[15:]) for line in rows if line.startswith('KWS background ')]
    require([r['group'] for r in groups] == list(GROUPS))
    commands, = [json.loads(line[13:]) for line in rows if line.startswith('KWS commands ')]
    require(len(commands['positive']) == 4)
    signatures = [r['sha256'] for r in groups] + [commands['sha256']]
    require(len(set(signatures)) == 4 and all(re.fullmatch('[0-9a-f]{64}', s) for s in signatures))
    for row in groups:
        limit = GROUPS[row['group']]
        stats = row['memoryKiB']
        require(row['negativeTrials'] == limit and set(row['positive']) == set(LEVELS))
        require(positive(row['cpuTicks']) and positive(row['ticksPerSecond']) and positive(row['audioMs']))
        require(type(row['reelHits']) is int and row['reelHits'] >= 0)
        require(stats['Threads'] == 1 and 0 < stats['RssAnon'] <= stats['VmRSS'] <= stats['VmHWM'] <= 65536)
        errors = set()
        for index, offset, count in row['falseTriggers']:
            require(type(index) is type(offset) is int and 0 <= index < limit // 10 and
                    offset in range(0, 320, 32) and positive(count) and (index, offset) not in errors)
            errors.add((index, offset))
    result = dict(inputs=inputs, samples=signatures, audioMs=sum(r['audioMs'] for r in groups),
                  cpuMs=round(sum(1000*r['cpuTicks']/r['ticksPerSecond'] for r in groups)),
                  hits={level: sum(hits(r['positive'][level]) for r in groups) for level in LEVELS},
                  negativeHits=sum(e[2] for r in groups for e in r['falseTriggers']),
                  reelHits=[r['reelHits'] for r in groups], commands=[hits(p) for p in commands['positive']],
                  anonKiB=[r['memoryKiB']['RssAnon'] for r in groups])

    if runtime:
        (size, sha), = re.findall(r'^ORT runtime ([1-9]\d*) bytes sha256=([0-9a-f]{64})$', text, re.M)
        require(CONFIG in inputs and inputs['/usr/lib/libonnxruntime.so'] == sha)
        result.update(runtimeBytes=int(size), peakRssKiB=max(r['memoryKiB']['VmHWM'] for r in groups))
        # Match every offset, background and command, including each false trigger.
        # Retain the ordered patterns in the evidence logs, not the summary.
        results = [{k: row[k] for k in ('group', 'sha256', 'audioMs', 'positive', 'falseTriggers', 'reelHits')}
                   for row in groups]
        return result, [*results, commands]
    return result


def compare_runtime(before, after, installed=None):
    previous, reference = parse(before, runtime=True)
    current, observed = parse(after, runtime=True)
    runtime = '/usr/lib/libonnxruntime.so'
    require(previous['inputs'][runtime] != current['inputs'][runtime])
    require(set(previous['inputs']) == set(current['inputs']))
    for key in set(previous['inputs']) - {runtime}:
        require(previous['inputs'][key] == current['inputs'][key])
    if installed is not None:
        require(all(installed.get(k) == v for k, v in current['inputs'].items()))
    if reference != observed:
        raise ValueError('ORT replay differs on one or more samples')
    return {'previous': previous, 'current': current}


def compare_graphs(logs, installed):
    """Compare two builds of the same models against every ordered detection."""
    prior = json.loads((logs / 'ram-prior.json').read_text())
    previous, expected = parse((logs / 'graphs-previous.log').read_text(), runtime=True)
    current, observed = parse((logs / 'graphs-current.log').read_text(), runtime=True)
    for result, image in ((previous, prior['installed']), (current, installed)):
        require(CONFIG in result['inputs'] and all(image.get(k) == v for k, v in result['inputs'].items()))
    changed = sorted(k for k in current['inputs'] if current['inputs'][k] != previous['inputs'][k])
    require(all(k.endswith('.ort') for k in changed))
    if expected != observed:
        raise ValueError('model builds disagree on one or more detections')
    return dict(version=prior['version'], changed=changed, samples=current['samples'],
                hits=current['hits'], reelHits=current['reelHits'], commands=current['commands'])


def compare(before, after, installed=None):
    previous, current = parse(before), parse(after)
    require(previous['samples'] == current['samples'] and previous['audioMs'] == current['audioMs'])
    require(previous['inputs']['/usr/bin/cmcc-kws'] != current['inputs']['/usr/bin/cmcc-kws'])
    for key in REQUIRED - {'/usr/bin/cmcc-kws'}:
        require(previous['inputs'][key] == current['inputs'][key])
    if installed is not None:
        require(CONFIG in current['inputs'] and all(installed.get(k) == v for k, v in current['inputs'].items()))
    return {'previous': previous, 'current': current}


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('previous', type=Path)
    parser.add_argument('current', type=Path)
    parser.add_argument('--runtime', action='store_true', help='change only ORT and require identical detections')
    args = parser.parse_args()
    compare_logs = compare_runtime if args.runtime else compare
    print(json.dumps(compare_logs(args.previous.read_text(), args.current.read_text()), indent=2))
