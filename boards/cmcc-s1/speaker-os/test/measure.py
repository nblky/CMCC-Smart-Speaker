#!/usr/bin/env python3
# SPDX-License-Identifier: GPL-2.0-only
"""Sample the S1 dashboard's read-only telemetry over USB, with no resident agent."""
import argparse
from datetime import datetime, timezone
import http.client
import json
from pathlib import Path
import statistics
import sys
import time

from usb import USB_ADDRESS, check, read_status


def identity():
    state = read_status('state')
    firmware = read_status('firmware-status')
    check(state['model'] == 'CMCC-S1' and state['usbIP'] == USB_ADDRESS, 'unexpected board or interface')
    check(state['version'] == firmware['upgrade']['installedVersion'] and state['kernel'] == firmware['kernel'],
          'inconsistent firmware information')
    check(firmware['bootMode'] in ('nand', 'ram'), 'unknown boot mode')
    return {'model': state['model'], 'version': state['version'], 'kernel': state['kernel'].split()[1],
            'bootMode': firmware['bootMode']}, state['uptime']


def telemetry(conn):
    # The existing dashboard requires an empty JSON POST even for this query.
    # No redirect handling, cookies, login attempt or arbitrary URL support.
    conn.request('POST', '/api/telemetry', b'{}', {'Content-Type': 'application/json', 'X-CMCC-Request': '1'})
    response = conn.getresponse()
    check(response.status == 200, f'telemetry HTTP {response.status}')
    raw = response.read(65537)
    check(len(raw) <= 65536, 'oversize telemetry')
    info = json.loads(raw)
    mem, cpu = info['mem'], info['cpu']
    total, available, ticks = mem['total_kb'], mem['available_kb'], cpu['jiffies']
    check(type(total) is int and type(available) is int and 0 < available <= total <= 256 * 1024, 'invalid memory')
    check(len(ticks) == 7 and all(type(n) is int and n >= 0 for n in ticks), 'bad CPU counters')
    return {'availableKiB': available, 'totalKiB': total, 'ticks': ticks,
            'maxSensorC': max((t['c'] for t in info['temps'] if type(t.get('c')) in (int, float)), default=None)}


def busy(first, last):
    delta = [end - start for start, end in zip(first, last)]
    check(sum(delta) > 0 and min(delta) >= 0, 'stalled or reset CPU counters')
    return round(100 * (sum(delta) - delta[3] - delta[4]) / sum(delta), 2)


def describe(rows):
    check(len(rows) >= 2 and len({r['totalKiB'] for r in rows}) == 1, 'incomplete or mixed snapshots')
    free = [r['availableKiB'] for r in rows]
    temps = [r['maxSensorC'] for r in rows if r['maxSensorC'] is not None]
    return {'samples': len(rows), 'elapsedSeconds': rows[-1]['seconds'], 'totalKiB': rows[0]['totalKiB'],
            'minAvailableKiB': min(free), 'medianAvailableKiB': statistics.median(free), 'maxAvailableKiB': max(free),
            'cpuBusyPercent': busy(rows[0]['ticks'], rows[-1]['ticks']), 'maxSensorC': max(temps, default=None)}


def sample(seconds):
    board, uptime = identity()
    stamp = datetime.now(timezone.utc).isoformat(timespec='seconds')
    conn = http.client.HTTPConnection(USB_ADDRESS, timeout=4)
    start = time.monotonic()
    rows = []
    try:
        for index in range(seconds + 1):
            time.sleep(max(0, start + index - time.monotonic()))
            row = telemetry(conn)
            row['seconds'] = round(time.monotonic() - start, 3)
            check(row['seconds'] - index < 1, 'missed sample, stop instead of issuing catch-up requests')
            if rows:
                busy(rows[-1]['ticks'], row['ticks'])
            rows.append(row)
    finally:
        conn.close()
    after, end_uptime = identity()
    check(after == board and abs(end_uptime - uptime - seconds) <= 5, 'board changed or rebooted during sampling')
    return dict(board=board, startedAt=stamp, summary=describe(rows), readings=rows)


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('output', type=Path, help='new JSON file on this host')
    parser.add_argument('--seconds', type=int, default=60)
    args = parser.parse_args()
    if not 1 <= args.seconds <= 3600 or args.output.exists():
        parser.error('use 1–3600 seconds and an unused file name')
    try:
        result = sample(args.seconds)
        with args.output.open('x') as stream:
            json.dump(result, stream, ensure_ascii=False, separators=(',', ':'))
            stream.write('\n')
        print(result['board'], result['summary'])
    except (OSError, ValueError, KeyError, TypeError, IndexError, http.client.HTTPException) as error:
        sys.exit(f'S1 telemetry stopped: {error}')
