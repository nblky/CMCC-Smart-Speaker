#!/usr/bin/env python3
# SPDX-License-Identifier: GPL-2.0-only
"""Exercise the packaged Rust mixer on snd_dummy in a NIC-less ARM64 guest."""
import argparse
import hashlib
import json
from pathlib import Path
import re
import sys

from resources import socket_times
from usb import check


def measurements(text, rust_sha, kernel):
    lines = text.splitlines()
    check(lines.count('CMCC_S1_OS_OK') == lines.count('S1-BENCH idle done') == 1 and
          'Kernel panic' not in text and 'oom-kill:' not in text and
          f'Linux version {kernel}-virt ' in text and 'cmcc_test=mixer-bench' in text,
          'incomplete mixer benchmark or wrong kernel')
    check(lines.count(f'{rust_sha}  /usr/bin/cmcc-sserverd') == 1, 'wrong Rust mixer')
    # In the guest we log a sample after each full pass. Check every pass,
    # including its sum, before deriving percentiles over the combined population.
    trace = [line for line in lines if line.startswith(('S1-BENCH ', 'S1-OS ALSA '))]
    check(len(trace) == 304 and trace[-1] == 'S1-BENCH idle done', 'incomplete benchmark trace')
    rows, elapsed = [], []
    for index in range(103):
        if 1 <= index <= 100:
            summary, points = trace[3*index-2:3*index]
            total = re.fullmatch(r'S1-OS ALSA stereo sweep: 101/101 levels, (\d+) us total socket time', summary)
            check(total, 'missing sweep total')
            elapsed.extend(socket_times(points, int(total[1])))
        row = trace[min(index, 100)*2 + index]
        match = re.fullmatch(r'S1-BENCH (\d+) (\d+) (\d+\.\d+) (\d+) (\d+) (\d+) (\d+) (\d+) (\d+) (\d+)', row)
        check(match and int(match[1]) == index, f'missing mixer sample {index}')
        pid, clock = int(match[2]), float(match[3])
        cpu, ticks, fds, pss, anon, high, threads = map(int, match.groups()[3:])
        check(pid > 1 and fds > 0 and threads == 2 and 0 < pss <= high and 0 < anon <= high,
              f'invalid mixer sample {index}')
        if rows:
            last = rows[-1]
            check(pid == last['pid'] and clock >= last['clock'] and cpu >= last['cpu'] and ticks >= last['ticks'],
                  'process changed or clock moved backwards')
        rows.append(dict(pid=pid, clock=clock, cpu=cpu, ticks=ticks, fds=fds, pss=pss, anon=anon, high=high))
    first, warm, start, end = rows[0], rows[100], rows[101], rows[102]
    idle = round(end['clock'] - start['clock'], 2)
    check(idle >= 600 and end['cpu'] > start['cpu'], 'short or stalled idle window')
    delta = end['ticks'] - start['ticks']
    cpu = 400 * delta / (end['cpu'] - start['cpu'])
    peak = max(r['pss'] for r in rows)
    check(cpu <= 1 and end['pss'] <= 2048 and peak <= 4096, 'Rust service exceeded its CPU or memory budget')
    check(first['fds'] == warm['fds'] == start['fds'] == end['fds'], 'mixer descriptor count changed')
    elapsed.sort()
    return dict(rustSha256=rust_sha, samples=len(elapsed), p50Us=elapsed[5049], p95Us=elapsed[9594],
                maxUs=elapsed[-1], startPssKiB=first['pss'], maxSampledPssKiB=peak, idlePssKiB=end['pss'],
                maxRssKiB=max(r['high'] for r in rows), anonDeltaKiB=warm['anon']-first['anon'],
                descriptors=end['fds'], threads=2, idleSeconds=idle, idleTicks=delta, idleSingleCpuPct=round(cpu, 5))


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('out', type=Path)
    parser.add_argument('--check-only', action='store_true', help='recheck an existing mixer-bench.log')
    args = parser.parse_args()
    try:
        if not args.check_only:
            from verify import boot
            boot(args.out, 'mixer-bench', None, None)
        log = args.out / 'virt/mixer-bench.log'
        sha = hashlib.sha256((args.out.parent / 'sserverd/cmcc-sserverd').read_bytes()).hexdigest()
        result = measurements(log.read_text(errors='replace'), sha, (args.out / 'kernel/kernel.release').read_text().strip())
        print(json.dumps(result, indent=2))
    except (OSError, ValueError) as error:
        sys.exit(f'S1 mixer benchmark stopped: {error}')
