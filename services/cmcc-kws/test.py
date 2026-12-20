#!/usr/bin/env python3
# SPDX-License-Identifier: GPL-2.0-only
"""Run the installed ARM64 KWS engine with local 16 kHz mono S16_LE samples."""
from pathlib import Path
import hashlib
import os
import socket
import subprocess
import time

root = Path('/build/cmcc-s1/target')
client, detector = socket.socketpair(socket.AF_UNIX, socket.SOCK_SEQPACKET)
client.settimeout(10)
process = subprocess.Popen([root / 'lib/ld-linux-aarch64.so.1', '--library-path',
                            f'/kws/usr/lib:{root}/lib:{root}/usr/lib', '/kws/usr/bin/cmcc-kws'],
                           stdin=detector)
detector.close()


def replay(data, expected, *, verbose=True, reset=True):
    if reset:
        client.sendall(b'R')
    data = bytes(16000) + data + bytes(32000)
    data += bytes(-len(data) % 32768)
    hits = 0
    start = time.monotonic()
    for offset in range(0, len(data), 512):
        assert client.send(data[offset:offset + 512]) == 512
        if (offset + 512) % 32768 == 0:
            while True:
                message = client.recv(64)
                if message == b'P':
                    break
                assert message == expected_label, message
                hits += 1
    if verbose:
        print(f'{len(data)/32000:.3f} s, hits={hits}, inference elapsed={time.monotonic()-start:.3f}s')
    if expected is not None:
        assert hits == expected, (hits, expected)
    return len(data) / 32000, hits


def memory():
    return {field: int(value.split()[0]) for field, value in
            (line.split(':', 1) for line in Path(f'/proc/{process.pid}/status').read_text().splitlines())
            if field in ('VmRSS', 'RssAnon', 'Threads', 'VmHWM')}


try:
    expected_label = b'W'
    replay(bytes(32000), 0)
    # A missing staged library must not silently fall back to the SDK target.
    library = Path('/kws/usr/lib/libsherpa-onnx-c-api.so')
    maps = Path(f'/proc/{process.pid}/maps').read_text().splitlines()
    runtime = Path('/kws/usr/lib/libonnxruntime.so')
    for active in (library, runtime):
        assert any(row.endswith(' ' + str(active)) for row in maps), f'wrong loaded library: {active}'
    print(f'ORT runtime {runtime.stat().st_size} bytes sha256={hashlib.sha256(runtime.read_bytes()).hexdigest()}')
    models = Path('/usr/share/cmcc-kws')
    if (models / 'cpu.conf').exists():
        graphs = {str(path) for path in models.glob('*.ort')}
        mapped = {line.split()[-1] for line in maps if line.endswith('.ort') and line.split()[1] in ('rw-p', 'r--p')}
        assert len(graphs) == 3 and graphs == mapped, (graphs, mapped)
        print('KWS private file mappings: 3/3 ORT graphs')
    print(f'sherpa library sha256={hashlib.sha256(library.read_bytes()).hexdigest()}')
    negative = Path('/samples/negative.pcm').read_bytes()
    positive = Path('/samples/positive.pcm').read_bytes()
    replay(negative, 0)
    for _ in range(2):
        replay(positive, 1)
    alt = Path('/samples/alternate.pcm')
    if alt.exists():
        cfg = Path('/run/cmcc-config')
        cfg.mkdir(exist_ok=True)
        saved = cfg / 's1-wake.txt'
        old = (models / 'keywords.txt').read_text().strip()
        new = 'x īng h é t īng t īng @星河听听'
        active = Path('/run/cmcc-kws.active')
        def switch(value, expect):
            tmp = cfg / 'new'
            tmp.write_text(value + '\n')
            tmp.replace(saved)
            replay(bytes(16000), 0, verbose=False)
            assert active.read_text().splitlines() == [str(process.pid), *expect.splitlines()]
        switch(new, new)
        replay(positive, 0)
        expected_label = 'W星河听听'.encode()
        replay(alt.read_bytes(), 1)
        switch('invalid @unavailable', new)
        replay(alt.read_bytes(), 1)
        both = old + '\n' + new
        switch(both, both)
        replay(alt.read_bytes(), 1)
        expected_label = b'W'
        replay(positive, 1)
        switch(old, old)
        replay(alt.read_bytes(), 0)
        print('single / invalid / dual / default, PID unchanged:', memory())
    # Reuse the same model across stream resets, as after a capture gap.
    # This checks repeatability and memory, not population-level accuracy.
    warm = memory()
    for _ in range(32):
        replay(negative, 0, verbose=False)
        replay(positive, 1, verbose=False)
    end = memory()
    print(f'64 alternating resets: warm={warm}, end={end} (KiB, threads)')
    assert end['Threads'] == 1 and end['RssAnon'] <= warm['RssAnon'] + 4096
    assert end['VmHWM'] <= 64 * 1024
    if os.environ.get('KWS_BACKGROUND') == '1':
        from background import GROUPS, evaluate, connected, inputs
        inputs()
        for group in GROUPS:
            evaluate(group, replay, memory, process.pid)
        connected(replay)
    elif Path('/corpus').is_dir():
        # Compare the ordered hit pattern as well as totals. An equal hit count
        # can hide regressions on individual voices or trigger offsets.
        corpus = hashlib.sha256(positive)
        for ms in range(0, 320, 16):
            replay(bytes(ms * 32) + positive, 1, verbose=False)
        print('20/20 keyword offsets detected once each', flush=True)
        for group, offsets, count in [('clips', (0, 64, 96, 144, 192), 52),
                                      ('holdout', (16, 32, 128, 176, 240), 60)]:
            folder = Path('/corpus') / group
            yes, no = sorted(folder.glob('pos-*.pcm')), sorted(folder.glob('neg-*.pcm'))
            assert len(yes) == 12 and len(no) == count
            hits = 0
            pattern = []
            for path in yes:
                data = path.read_bytes()
                corpus.update(hashlib.sha256(data).digest())
                for ms in offsets:
                    _, detected = replay(bytes(ms * 32) + data, None, verbose=False)
                    assert detected <= 1, 'duplicate trigger'
                    hits += detected
                    pattern.append(str(detected))
            for path in no:
                data = path.read_bytes()
                corpus.update(hashlib.sha256(data).digest())
                replay(data, 0, verbose=False)
            print(f'{group} pattern={"".join(pattern)}')
            print(f'{group}: {hits}/60 positive trials, 0/{count} negative triggers', flush=True)
        print(f'corpus sha256={corpus.hexdigest()}', flush=True)
    # No R events between these chunks. Exercise an always-on stream, including
    # long stretches without any detection and a keyword after every stretch.
    minutes = int(os.environ.get('KWS_STREAM_MINUTES') or '0')
    if minutes:
        assert 1 <= minutes <= 1440 and positive and negative
        client.sendall(b'R')
        elapsed = 0
        for minute in range(1, minutes + 1):
            while elapsed < minute * 60:
                elapsed += replay(negative, 0, verbose=False, reset=False)[0]
            elapsed += replay(positive, 1, verbose=False, reset=False)[0]
            current = memory()
            if minute in (1, minutes) or minute % 10 == 0:
                print(f'continuous audio={elapsed:.3f}s positives={minute} {current}', flush=True)
            assert current['Threads'] == 1 and current['RssAnon'] <= end['RssAnon'] + 4096
            assert current['VmHWM'] <= 64 * 1024
finally:
    client.close()
    if process.wait(timeout=10):
        raise RuntimeError(f'KWS process exited with status {process.returncode}')
assert process.returncode == 0
