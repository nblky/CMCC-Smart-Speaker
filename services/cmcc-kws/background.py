# SPDX-License-Identifier: GPL-2.0-only
"""Stress an installed KWS with reproducible synthetic speech mixtures. Host tests only."""
from array import array
import hashlib
import json
import math
import os
from pathlib import Path
import sys

SNR = (20, 10, 5, 0)
# Five shifted positives and ten shifted negatives per synthetic recording.
# Different phases of the streaming encoder can change the decoded token path.
GROUPS = {
    'clips': (52, (0, 48, 112, 176, 240)),
    'holdout': (60, (16, 32, 128, 176, 240)),
    'independent': (60, (16, 32, 128, 176, 240)),
}


def mix(voice, noise, offset, snr):
    """Whole-clip energy ratio in dB. Apply one common gain to avoid clipping."""
    n = len(voice)
    if not n or not noise or offset < 0:
        raise ValueError('empty mixture or negative offset')
    start = (-offset) % len(noise)
    background = noise[start:start + n]
    if len(background) < n:
        missing = n - len(background)
        background.extend((noise * ((missing + len(noise) - 1) // len(noise)))[:missing])
    speech_power = sum(x * x for x in voice)
    noise_power = sum(x * x for x in background)
    if not speech_power or not noise_power:
        raise ValueError('silent mixture input')
    weight = math.sqrt(speech_power / noise_power) * 10 ** (-snr / 20)
    samples = [x + weight * y for x, y in zip(voice, background)]
    gain = 30000 / max(30000, max(map(abs, samples)))
    return array('h', (round(x * gain) for x in samples)).tobytes()


def cpu_ticks(pid):
    fields = Path(f'/proc/{pid}/stat').read_text().rsplit(')', 1)[1].split()
    return int(fields[11]) + int(fields[12])


def evaluate(group, replay, memory, pid):
    if sys.byteorder != 'little' or array('h').itemsize != 2:
        raise RuntimeError('requires little-endian PCM16')
    count, offsets = GROUPS[group]
    directory = Path('/corpus') / group
    yes = sorted(directory.glob('pos-*.pcm'))
    no = sorted(directory.glob('neg-*.pcm'))
    if len(yes) != 12 or len(no) != count:
        raise ValueError(f'unexpected corpus size in {group}')
    for path in yes + no:
        size = path.stat().st_size
        if not 0 < size <= 32000 * 10 or size % 2:
            raise ValueError('invalid PCM16 size')
    noise = array('h', b''.join(p.read_bytes() for p in no if int(p.stem.split('-')[-1]) > 8))
    signature = hashlib.sha256()
    seconds = 0
    start = cpu_ticks(pid)

    def play(data):
        nonlocal seconds
        signature.update(hashlib.sha256(data).digest())
        elapsed, hits = replay(data, None, verbose=False)
        seconds += elapsed
        return hits

    patterns = {'clean': []} | {str(db): [] for db in SNR}
    for index, path in enumerate(yes):
        voice = array('h', path.read_bytes())
        for j, label in enumerate(patterns):
            pcm = (voice.tobytes() if label == 'clean' else
                   mix(voice, noise, index * 12659 + (j - 1) * 36173, int(label)))
            for ms in offsets:
                hits = play(bytes(ms * 32) + pcm)
                if hits > 1:
                    raise ValueError('multiple triggers on one keyword')
                patterns[label].append(str(hits))
    errors = []
    for index, path in enumerate(no):
        pcm = path.read_bytes()
        for ms in range(0, 320, 32):
            hits = play(bytes(ms * 32) + pcm)
            if hits:
                errors.append([index, ms, hits])
    # One uninterrupted reel, no gaps or detector resets at phrase boundaries.
    reel = play(b''.join(p.read_bytes() for p in no))
    current = memory()
    if current['Threads'] != 1 or current['VmHWM'] > 65536:
        raise ValueError('KWS resource limit exceeded')
    row = dict(group=group, sha256=signature.hexdigest(), audioMs=round(seconds * 1000),
               positive={k: ''.join(v) for k, v in patterns.items()}, negativeTrials=count * 10,
               falseTriggers=errors, reelHits=reel, cpuTicks=cpu_ticks(pid) - start,
               ticksPerSecond=os.sysconf('SC_CLK_TCK'), memoryKiB=current)
    print('KWS background ' + json.dumps(row, separators=(',', ':')), flush=True)


def inputs():
    names = ['bin/cmcc-kws', 'lib/libsherpa-onnx-c-api.so', 'lib/libonnxruntime.so']
    root = Path('/kws/usr')
    paths = [root / name for name in names] + sorted((root / 'share/cmcc-kws').glob('*'))
    hashes = {}
    for path in paths:
        with path.open('rb') as handle:
            hashes['/' + str(path.relative_to('/kws'))] = hashlib.file_digest(handle, 'sha256').hexdigest()
    print('KWS inputs ' + json.dumps(hashes, sort_keys=True), flush=True)


def connected(replay):
    signature = hashlib.sha256()
    patterns = []
    for index in range(4):
        files = sorted((Path('/corpus/commands') / str(index)).glob('pos-*.pcm'))
        if len(files) != 12:
            raise ValueError('need four voices at three speeds for each command')
        pattern = []
        for path in files:
            data = path.read_bytes()
            if not 0 < len(data) <= 320000 or len(data) % 2:
                raise ValueError('invalid command recording')
            for ms in (16, 32, 128, 176, 240):
                sample = bytes(ms * 32) + data
                signature.update(hashlib.sha256(sample).digest())
                _, hits = replay(sample, None, verbose=False)
                if hits > 1:
                    raise ValueError('duplicate command trigger')
                pattern.append(str(hits))
        patterns.append(''.join(pattern))
    print('KWS commands ' + json.dumps(dict(sha256=signature.hexdigest(), positive=patterns)), flush=True)
