#!/usr/bin/env python3
# SPDX-License-Identifier: GPL-2.0-only
"""Extract the bounded S1 mixer and transport histories from a local live report."""
import argparse
from datetime import datetime, timezone
import json
from pathlib import Path
import re
import sys

HEADER = '[S1 audio events, UTC]'
TIME = r'(?P<utc>\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d\.\d{3}Z) '
EVENT = re.compile(
    TIME +
    r'(?:voice=(?P<phase>offline|idle|listening|thinking|speaking|error)|'
    r'(?P<source>key-11[45]|sserverd|tr-volume|socket|web|bluetooth|airplay|esphome|sendspin|local-voice)'
    r'(?: held_ms=(?P<held>\d{1,10}))? level=(?P<before>\d{1,3})->(?P<after>\d{1,3})(?: result=(?P<result>failed))?)')
TRANSPORT = re.compile(
    TIME + r'transport=(?P<transport>web|key-164|esphome|local-voice) '
    r'source=(?P<receiver>airplay|dlna|bluetooth|queue) command=(?P<command>[PRSMAN]) result=(?P<result>sent|failed)')
FALLBACK = re.compile(TIME + r'transport=(?P<transport>local-voice) result=(?P<result>unmatched|timeout)')


def events(text):
    lines = text.splitlines()
    if lines.count(HEADER) != 1:
        raise ValueError('expected one live S1 audio event section')
    result = []
    playback = 0
    for line in lines[lines.index(HEADER) + 1:]:
        if not line:
            break
        # The gateway appends its own ring after the mixer snapshot. The
        # volume API has only the mixer ring. Each has a separate limit.
        transport = TRANSPORT.fullmatch(line) or FALLBACK.fullmatch(line)
        if transport:
            playback += 1
            if playback > 32:
                raise ValueError('oversized S1 playback event section')
            result.append(transport.groupdict())
            continue
        match = EVENT.fullmatch(line)
        if not match or playback or len(result) >= 32:
            raise ValueError('invalid or oversized S1 audio event section')
        item = {k: v for k, v in match.groupdict().items() if v is not None}
        if 'source' in item:
            if item['source'].startswith('key-') != ('held' in item):
                raise ValueError('unexpected or missing key duration')
            if 'held' in item:
                item['heldMs'] = int(item.pop('held'))
            for field in ('before', 'after'):
                item[field] = int(item[field])
                if item[field] > 100:
                    raise ValueError('invalid audio level')
            if 'result' in item and item['before'] != item['after']:
                raise ValueError('failed write changed committed level')
        result.append(item)
    return result


def check_api_history(text):
    """Compare the two independent views of a synthetic, non-wrapping trace."""
    bodies = re.findall(r'^S1-AUDIO-EVENTS (.+)$', text, re.M)
    if len(bodies) != 1 or len(bodies[0].encode()) > 4096:
        raise ValueError('missing, duplicate or oversized history response')
    expected = [row for row in events(text) if 'transport' not in row]
    for row in expected:
        timestamp = datetime.strptime(row.pop('utc'), '%Y-%m-%dT%H:%M:%S.%fZ').replace(tzinfo=timezone.utc)
        row['atMs'] = int(timestamp.timestamp()) * 1000 + timestamp.microsecond // 1000
        if 'source' in row:
            row['failed'] = row.pop('result', '') == 'failed'
    # Typed comparison: json booleans must not match Python integers 0 or 1.
    wanted = json.dumps({'events': expected, 'truncated': False}, sort_keys=True)
    if json.dumps(json.loads(bodies[0]), sort_keys=True) != wanted:
        raise ValueError('history API differs from diagnostic download')


def check_replay(text):
    """Match the QEMU input sequence, not the timing of a specific guest run."""
    trace = events(text)
    keys = [event for event in trace if event.get('source', '').startswith('key-')]
    levels = [40, 42, 50, 58, 67, 75, 83, 92, 100, 100]
    expected = [('key-115', 33, 42)] + [('key-115', a, b) for a, b in zip(levels, levels[1:])]
    expected.append(('key-114', 100, 92))
    if ([(e['source'], e['before'], e['after']) for e in keys] != expected or
            any(e['heldMs'] < 55 or 'result' in e for e in keys)):
        raise ValueError('unexpected contact sequence or duration')
    commands = [(e['source'], e['before'], e['after'], e.get('result')) for e in trace
                if 'source' in e and 'heldMs' not in e]
    if commands != [('sserverd', 24, 24, 'failed'), ('tr-volume', 24, 33, None),
                    ('tr-volume', 42, 33, None), ('tr-volume', 33, 40, None)]:
        raise ValueError('unexpected command sequence after mixer restart')
    phases = [e['phase'] for e in trace if 'phase' in e]
    if phases[-6:] != ['listening', 'thinking', 'speaking', 'idle', 'speaking', 'idle']:
        raise ValueError('unexpected voice phase sequence')
    return {'keyUpEvents': len(keys) - 1, 'keyDownEvents': 1, 'heldMs': keys[0]['heldMs']}


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('report', type=Path)
    args = parser.parse_args()
    try:
        print(json.dumps(events(args.report.read_text(errors='replace')), indent=2))
    except (OSError, ValueError) as error:
        sys.exit(f'S1 audio history unavailable: {error}')
