#!/usr/bin/env python3
# SPDX-License-Identifier: GPL-2.0-only
"""Read only the old S1 firmware's WAK4 counters, with no device changes."""
import argparse
import http.client
import json
from statistics import median
import sys
import time

from capture_watch import summarize
from usb import USB_ADDRESS, check, read_status


def sample(voice):
    check(voice['arrayReady'] is True and voice['phase'] not in ('muted', 'offline') and
          isinstance(voice['microphoneDbfs'], list) and len(voice['microphoneDbfs']) == 4, 'array inactive')
    meter = voice['wakeMeter']
    capture = meter['capture']
    detectors = meter['detectors']
    check(isinstance(detectors, list) and len(detectors) == 5, 'expected five WAK4 detector slots')
    flags = {key: meter[key] for key in ('echoActive', 'referenceActive', 'spatialWake')}
    check(all(type(value) is bool for value in flags.values()) and
          voice['echoCancellation'] is (flags['echoActive'] and flags['referenceActive']), 'inconsistent AEC state')
    common = {k: capture[k] for k in ('periods', 'xruns', 'overBudget', 'partialReads', 'interrupts', 'maxUs', 'meanUs')}
    common.update({k: meter[k] for k in ('captureGaps', 'processingErrors', 'droppedFrames')})
    rows = [{**common, **{k: slot[k] for k in ('confirmedFrames', 'hits', 'sendErrors')}} for slot in detectors]
    check(all(type(value) is int and 0 <= value <= 0xffffffff for row in rows for value in row.values()) and
          common['periods'] > 0 and common['periods'] % 25 == 0 and common['overBudget'] <= common['periods'] and
          all(row['confirmedFrames'] % 64 == 0 for row in rows), 'invalid WAK4 counter')
    return rows, {**flags, 'echoCancellation': voice['echoCancellation']}


def identity(get):
    check(get('security')['usb'] is True, 'expected the direct USB management link')
    state, firmware = get('state'), get('firmware-status')
    check(state['model'] == 'CMCC-S1' and state['usbIP'] == USB_ADDRESS and firmware['bootMode'] == 'nand' and
          state['version'] == firmware['upgrade']['installedVersion'] and state['kernel'] == firmware['kernel'],
          'wrong S1 hardware or inconsistent boot state')
    return {'firmware': state['version'], 'kernel': state['kernel'].split()[1]}


def observe(seconds, get=read_status):
    before = identity(get)
    samples = []
    start = time.monotonic()
    for i in range(seconds + 1):
        time.sleep(max(0, start + i - time.monotonic()))
        samples.append(sample(get('voice')))
        elapsed = time.monotonic() - start
        check(elapsed - i < 1, 'missed capture sample')
    check(identity(get) == before, 'S1 changed during measurement')
    stats = [summarize([rows[n] for rows, _ in samples]) for n in range(5)]
    check(stats[0]['delta']['confirmedFrames'] > 0, 'no main detector progress')
    return dict(**before, channels=4, elapsedSeconds=round(elapsed, 3), primary=stats[0],
                otherDetectors=[{k: row['delta'][k] for k in ('confirmedFrames', 'hits', 'sendErrors')}
                                for row in stats[1:]],
                medianSampledMeanUs=median(rows[0]['meanUs'] for rows, _ in samples),
                activeSampleCounts={k: sum(flags[k] for _, flags in samples) for k in samples[0][1]})


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--seconds', type=int, default=60)
    args = parser.parse_args()
    if not 5 <= args.seconds <= 3600:
        parser.error('choose 5–3600 seconds')
    try:
        print(json.dumps(observe(args.seconds), indent=2))
    except (OSError, ValueError, KeyError, TypeError, IndexError, http.client.HTTPException) as error:
        sys.exit(f'S1 baseline stopped: {error}')
