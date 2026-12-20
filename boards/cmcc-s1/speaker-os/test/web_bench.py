#!/usr/bin/env python3
# SPDX-License-Identifier: GPL-2.0-only
"""Measure concurrent management traffic against only the packed S1 guest."""
import argparse
import json
from pathlib import Path
import re
from statistics import median
import sys

from usb import check

FILES = ('/usr/bin/cmcc-web', '/usr/bin/cmcc-sserverd', '/usr/share/cmcc-speaker-ui/app.js.gz')


def web_measurements(text, installed, candidate):
    lines = text.splitlines()
    check(lines.count('CMCC_S1_OS_OK') == 1 and 'Kernel panic' not in text and 'oom-kill:' not in text
          and f"Linux version {candidate['kernel']}-virt " in text and 'cmcc_test=web-bench' in text,
          'incomplete web benchmark or wrong kernel')
    # Older firmware installed the UI separately. In the embedded build,
    # cmcc-web's digest already covers all dashboard assets.
    for name in FILES:
        if name == '/usr/share/cmcc-speaker-ui/app.js.gz' and name not in installed:
            continue
        check(lines.count(f'{installed[name]}  {name}') == 1, f'web benchmark has different {name}')
    rows = [line for line in lines if line.startswith(('S1-WEB ', 'S1-PUT '))]
    check(len(rows) == 314 and rows[0] == 'S1-WEB version ' + candidate['version'] and
          rows[-1] == 'S1-WEB complete', 'incomplete web benchmark or different firmware')
    elapsed, samples, processes = [], [], set()
    for run in range(3):
        block = rows[1+104*run:105+104*run]
        for line in block[1:102]:
            duration = re.fullmatch(r'S1-PUT ([1-9]\d*)', line)
            check(duration, 'missing PUT duration')
            elapsed.append(int(duration[1]))
        sample = {}
        for stage, line in zip(('boot', 'loaded', 'settled'), (block[0], block[-2], block[-1])):
            values = re.fullmatch(rf'S1-WEB {run+1} {stage} (\d+) (\d+) (\d+) (\d+) (\d+) (\d+)', line)
            check(values, f'missing {stage} measurement')
            pid, ticks, pss, anon, peak, threads = map(int, values.groups())
            check(pid > 1 and 0 < anon <= peak and 0 < pss <= peak and threads > 0, 'invalid gateway stats')
            if stage == 'boot':
                check(pid not in processes, 'gateway was not restarted')
                processes.add(pid)
                instance, start = pid, ticks
            else:
                check(pid == instance and ticks >= last, 'gateway changed during benchmark')
            if stage == 'loaded':
                sample['cpuTicks'] = ticks - start
            last = ticks
            sample[stage + 'PssKiB'] = pss
        samples.append(sample)
    elapsed.sort()
    return dict(samples=len(elapsed), p50Us=elapsed[151], p95Us=elapsed[287], maxUs=elapsed[-1],
                **{name: median(row[name] for row in samples) for name in samples[0]})


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('out', type=Path)
    parser.add_argument('--check-only', action='store_true')
    args = parser.parse_args()
    try:
        from acceptance import manifest, PACKAGE
        from verify import boot
        if not args.check_only:
            boot(args.out, 'web-bench', None, None)
        raw = (args.out / 'virt/web-bench.log').read_text(errors='replace')
        hashes = {path: sha for sha, path in re.findall(r'^([a-f0-9]{64})  (/usr/\S+)$', raw, re.M)}
        print(json.dumps(web_measurements(raw, hashes, manifest(args.out / PACKAGE)), indent=2))
    except (OSError, KeyError, ValueError) as error:
        sys.exit(f'S1 Web benchmark stopped: {error}')
