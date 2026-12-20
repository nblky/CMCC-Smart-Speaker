#!/usr/bin/env python3
# SPDX-License-Identifier: GPL-2.0-only
"""Observe an already open trial microphone over USB. No control requests or recorded audio."""
import argparse
import http.client
import json
from pathlib import Path
import re
import sys
import tarfile
import time

from usb import check, check_services, inspect, read_status

PATHS = ('v1/audio', 'integrations', 'v1/device/runtime', 'voice')
TOTALS = ('periods', 'xruns', 'overBudget', 'captureGaps', 'partialReads', 'interrupts',
          'confirmedFrames', 'hits', 'sendErrors')
# The capture thread clears WakeMeter after reporting 25 periods. These
# fields describe only the last window and must never be differenced.
WINDOW = ('processingErrors', 'droppedFrames', 'maxUs')


def reading(snapshot, initial):
    runtime = snapshot['v1/device/runtime']
    check(all(runtime[k] == initial['v1/device/runtime'][k] for k in ('firmware', 'kernel', 'version')),
          'trial changed during sampling')
    status = check_services({**initial, **snapshot}.__getitem__, True, trial_mic='open')
    meter = snapshot['voice']['wakeMeter']
    capture = meter['capture']
    detectors = meter['detectors']
    check(isinstance(detectors, list) and len(detectors) == 5, 'missing S1 detector slots')
    for i, counters in enumerate(detectors):
        check(all(type(counters[k]) is int and 0 <= counters[k] <= (0 if i else 0xffffffff)
                  for k in ('confirmedFrames', 'hits', 'sendErrors')), 'unexpected detector count or beam activity')
    values = {k: status['capture'][k] for k in ('periods', 'xruns', 'overBudget', 'captureGaps',
                                              'processingErrors', 'droppedFrames')}
    values.update({k: capture[k] for k in ('partialReads', 'interrupts', 'maxUs')})
    values.update({k: detectors[0][k] for k in ('confirmedFrames', 'hits', 'sendErrors')})
    check(all(type(n) is int and 0 <= n <= 0xffffffff for n in values.values()) and
          values['periods'] % 25 == values['confirmedFrames'] % 64 == 0 and values['overBudget'] <= values['periods'],
          'invalid WAK4 counters')
    # Persist only bounded diagnostics. No levels, speech, addresses, names or timestamps.
    return values


def summarize(rows):
    check(len(rows) >= 2, 'insufficient capture samples')
    stale = longest = 0
    for prev, current in zip(rows, rows[1:]):
        check(all(current[k] >= prev[k] for k in TOTALS), 'capture or detector counters reset')
        check(current['periods'] > prev['periods'], 'capture stopped progressing')
        stale = stale + 1 if current['confirmedFrames'] == prev['confirmedFrames'] else 0
        longest = max(longest, stale)
    counters = {k: rows[-1][k] - rows[0][k] for k in TOTALS}
    return dict(samples=len(rows), delta=counters, longestUnchangedIntervals=longest,
                sampledWindowMax={k: max(row[k] for row in rows) for k in WINDOW})


def guest_watch(text):
    initial = {key: json.loads(body) for key, body in re.findall(r'^S1-MIC-API open (\S+) (.+)$', text, re.M)}
    entries = re.findall(r'^S1-WATCH (\d+) (\S+) (.+)$', text, re.M)
    check([(int(n), key) for n, key, _ in entries] == [(n, k) for n in range(9) for k in PATHS],
          'incomplete or duplicate capture samples')
    rows = [reading({k: json.loads(raw) for _, k, raw in entries[i:i+len(PATHS)]}, initial)
            for i in range(0, len(entries), len(PATHS))]
    result = summarize(rows)
    check(result['delta']['confirmedFrames'] > 0 and result['delta']['hits'] == 0,
          'no KWS progress or unexpected wake on silent input')
    return result


def observe(package, seconds):
    # Verify the exact trial image and open mic before polling. Only four
    # dynamic endpoints are needed in the loop. Check all guards again at exit.
    initial = {}

    def get(path):
        initial[path] = read_status(path)
        return initial[path]

    before = inspect(package, False, get=get, trial_mic='open')
    rows = []
    start = time.monotonic()
    for i in range(seconds + 1):
        time.sleep(max(0, start + i - time.monotonic()))
        snapshot = {path: read_status(path) for path in PATHS}
        rows.append(reading(snapshot, initial))
        elapsed = time.monotonic() - start
        check(elapsed - i < 1, 'missed capture sample')
    after = inspect(package, False, get=read_status, trial_mic='open')
    check(before['installed'] == after['installed'] and before['kernel'] == after['kernel'], 'trial version changed')
    result = summarize(rows)
    result.update(firmware=before['installed'], elapsedSeconds=round(elapsed, 3))
    return result


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('package', type=Path)
    parser.add_argument('--seconds', type=int, default=60)
    args = parser.parse_args()
    if not 5 <= args.seconds <= 3600:
        parser.error('choose 5–3600 seconds')
    try:
        report = observe(args.package, args.seconds)
        print(json.dumps(report, indent=2))
        check(report['delta']['confirmedFrames'] > 0, 'no reported KWS progress')
    except (OSError, ValueError, KeyError, TypeError, IndexError, http.client.HTTPException, tarfile.TarError) as error:
        sys.exit(f'S1 capture sampling stopped: {error}')
