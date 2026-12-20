# SPDX-License-Identifier: GPL-2.0-only
"""Repeat the RAM boot with the same virtual board, kernel and test overlay."""
import json
from pathlib import Path
import re
import shutil
from statistics import median
import tempfile

from usb import check


LABELS = ('previous', 'current')
ROOTFS = 'rootfs/rootfs.cpio.xz'


def baseline(record):
    return dict(version=record['candidate']['version'], kernel=record['candidate']['kernel'],
                rootfs=record['sha256'][ROOTFS], installed=record['installed'])


def run(out, logs, previous, *, steady=False):
    from acceptance import digest
    from check_release import evidence
    from verify import boot
    prior = json.loads((evidence(previous) / 'results.json').read_text())
    check(digest(previous / ROOTFS) == prior['sha256'][ROOTFS], 'changed previous RAM filesystem')
    reference = dict(baseline(prior), includeSatellite=True)
    (logs / 'ram-prior.json').write_text(json.dumps(reference, indent=2) + '\n')
    # Do not overwrite the standard acceptance logs or write into the old archive.
    with tempfile.TemporaryDirectory(dir=out) as tmp:
        for label, root in zip(LABELS, (previous, out)):
            stage = Path(tmp) / label
            (stage / 'virt').mkdir(parents=True)
            (stage / 'rootfs').symlink_to((root / 'rootfs').resolve())
            for name in ('Image', 'mixer', 'put', 'pace.so'):
                (stage / 'virt' / name).symlink_to((out / 'virt' / name).resolve())
        for index in range(1, 4):
            for label in (LABELS if index % 2 else reversed(LABELS)):
                stage = Path(tmp) / label
                suffix = '-steady' if steady else ''
                boot(stage, 'ram', None, None, suffix=suffix)
                prefix = 'steady' if steady else 'pair'
                shutil.copyfile(stage / f'virt/ram{suffix}.log', logs / f'{prefix}-ram-{label}-{index}.log')
    check(digest(previous / ROOTFS) == prior['sha256'][ROOTFS], 'previous filesystem changed during comparison')


def sample(text, expected):
    check(text.splitlines().count('CMCC_S1_OS_OK') == 1 and 'oom-kill:' not in text and 'Kernel panic' not in text
          and 'cmcc_test=ram' in text and 'K/262144K available' in text
          and f"Linux version {expected['kernel']}-virt " in text, 'wrong RAM comparison guest')
    runtime, = re.findall(r'^S1-GUEST-API v1/device/runtime (.+)$', text, re.M)
    check(json.loads(runtime)['firmware'] == expected['version'], 'RAM comparison firmware mismatch')
    assets = re.findall(r'^([a-f0-9]{64})  (/usr/\S+)$', text, re.M)
    check(len(assets) == len(expected['installed']) and {p: h for h, p in assets} == expected['installed'],
          'RAM comparison guest assets mismatch')
    available, = re.findall(r'^S1-OS MemAvailable:\s+(\d+) kB$', text, re.M)
    kws, = re.findall(r'^S1-OS cmcc-kws Pss: (\d+) kB VmRSS:\s+(\d+) kB RssAnon:\s+(\d+) kB Threads:\s+1\s*$', text, re.M)
    pss, rss, anon = map(int, kws)
    check(0 < anon <= rss <= 65536 and 0 < pss <= rss and 0 < int(available) < 262144, 'invalid RAM sample')
    result = dict(availableKiB=int(available), pssKiB=pss, anonKiB=anon)
    if expected.get('includeSatellite'):
        voice, = re.findall(r'^S1-OS linux-voice-ass Pss: (\d+) kB VmRSS:\s+(\d+) kB RssAnon:\s+(\d+) kB '
                            r'Threads:\s+[1-9]\d* *$', text, re.M)
        pss, rss, anon = map(int, voice)
        check(0 < anon <= rss <= 262144 and 0 < pss <= rss, 'invalid satellite RAM sample')
        result.update(voicePssKiB=pss, voiceAnonKiB=anon)
    return result


def summarize(logs, record):
    previous = json.loads((logs / 'ram-prior.json').read_text())
    current = baseline(record)
    if 'includeSatellite' in previous:
        check(previous['includeSatellite'] is True, 'invalid satellite comparison flag')
        current['includeSatellite'] = True
    check(previous['kernel'] == current['kernel'] and previous['version'] != current['version']
          and re.fullmatch('[a-f0-9]{64}', previous['rootfs']) and previous['rootfs'] != current['rootfs'],
          'need two distinct RAM images on the same kernel')
    result = {}
    for label, source in zip(LABELS, (previous, current)):
        rows = [sample((logs / f'pair-ram-{label}-{n}.log').read_text(errors='replace'), source) for n in (1, 2, 3)]
        result[label] = dict(version=source['version'], runs=rows,
                             median={k: median(row[k] for row in rows) for k in rows[0]})
    return result


STEADY_LOGS = {f'steady-ram-{label}-{n}.log' for label in LABELS for n in (1, 2, 3)}
TASKS = {'cmcc-sserverd', 'cmcc-web', 'cmcc-kws', 'linux-voice-ass', 'pulseaudio'}


def steady_sample(text):
    """Median of the last five seconds within one boot, not 13 independent trials."""
    snapshots = re.findall(r'^S1-STEADY (\d+) (.+)$', text, re.M)
    check('cmcc_steady=1' in text and [int(n) for n, _ in snapshots] == list(range(13)), 'missing steady RAM data')
    processes = re.findall(r'^S1-PSS (\d+) (\S+) (\d+)$', text, re.M)
    check(len(processes) == 13 * len(TASKS), 'missing process samples')
    rows = []
    for n, body in snapshots:
        fields = [(name, int(value)) for name, value in re.findall(r'(\w+):(\d+)', body)]
        metrics = dict(fields)
        check(len(fields) == len(metrics) and {'MemAvailable', 'AnonPages', 'Slab', 'Cached'} <= metrics.keys()
              and all(0 <= v <= 262144 for v in metrics.values()) and metrics['MemAvailable'] > 0,
              'bad steady memory fields')
        pss = {name: int(value) for index, name, value in processes if n == index}
        check(set(pss) == TASKS and 0 < sum(pss.values()) < 262144 and min(pss.values()) > 0, 'bad steady PSS')
        rows.append(dict(availableKiB=metrics['MemAvailable'], anonKiB=metrics['AnonPages'],
                         slabKiB=metrics['Slab'], cacheKiB=metrics['Cached'], totalPssKiB=sum(pss.values())))
    return {key: median(r[key] for r in rows[-5:]) for key in rows[0]}


def steady_summary(logs, record):
    prior = json.loads((logs / 'ram-prior.json').read_text())
    result = {}
    for label, source in zip(LABELS, (prior, baseline(record))):
        runs = []
        for n in (1, 2, 3):
            text = (logs / f'steady-ram-{label}-{n}.log').read_text(errors='replace')
            sample(text, source)
            runs.append(steady_sample(text))
        result[label] = dict(version=source['version'], runs=runs,
                             median={k: median(row[k] for row in runs) for k in runs[0]})
    return result
