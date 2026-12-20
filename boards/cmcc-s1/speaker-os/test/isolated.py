#!/usr/bin/env python3
# SPDX-License-Identifier: GPL-2.0-only
"""Test the accepted S1 programs with synthetic audio in a private tmpfs tree."""
import argparse
from pathlib import Path
import hashlib
import io
import json
import re
import subprocess
import sys
import tarfile
import tempfile

from acceptance import digest
from check_release import evidence
from usb import USB_ADDRESS, check, read_status

HERE = Path(__file__).resolve().parent
LIBS = ('ld-linux-aarch64.so.1', 'libc.so.6', 'libgcc_s.so.1', 'libstdc++.so.6', 'libm.so.6')


def inputs(out, samples, tmp, record):
    for key in ('positive.pcm', 'negative.pcm'):
        data = (samples / key).read_bytes()
        check(0 < len(data) < 6 * 32768 - 48000 and not len(data) % 2, 'invalid mono S16_LE test sample')
        yield key, data
    yield 'isolated', (tmp / 'isolated').read_bytes()
    for lib in LIBS:
        yield 'root/lib/' + lib, (tmp / lib).read_bytes()
    if '/usr/share/cmcc-kws/base.txt' in record['installed']:
        name = 'usr/share/cmcc-kws/base.txt'
        data = (out / 'kws' / name).read_bytes()
        check(not data and hashlib.sha256(data).hexdigest() == record['installed']['/' + name], 'invalid KWS base')
        yield 'root/' + name, data
    for name in ('usr/bin/cmcc-sserverd', 'usr/bin/cmcc-kws', 'usr/lib/libonnxruntime.so',
                 'usr/lib/libsherpa-onnx-c-api.so', *('usr/share/cmcc-kws/' + item for item in (
                     'cpu.conf', 'keywords.txt', 'tokens.txt', 'encoder.int8.ort', 'decoder.ort', 'joiner.int8.ort'))):
        path = out.parent / 'sserverd/cmcc-sserverd' if name.endswith('/cmcc-sserverd') else out / 'kws' / name
        data = path.read_bytes()
        check(hashlib.sha256(data).hexdigest() == record['installed']['/' + name], f'unverified program input {name}')
        yield 'root/' + name, data


def pack(out, samples, builder, volume):
    record = json.loads((evidence(out) / 'results.json').read_text())
    archive = out / 'isolated.tar'
    with tempfile.TemporaryDirectory(dir=out) as folder:
        tmp = Path(folder)
        subprocess.run(['docker', 'run', '--rm', '--platform', 'linux/arm64', '--network', 'none',
                        '-v', f'{volume}:/build:ro', '-v', f'{tmp.resolve()}:/stage', '-v', f'{HERE}:/test:ro',
                        builder, 'sh', '-ec', 'cd /build/cmcc-s1/target/lib; cp -L "$@" /stage/; '
                        '/build/toolchain/bin/aarch64-none-linux-gnu-gcc -Os -Wall -Wextra -Werror -s '
                        '/test/isolated.c -o /stage/isolated', 'sh', *LIBS], check=True)
        with tarfile.open(tmp / 'bundle', 'w', format=tarfile.USTAR_FORMAT) as output:
            for name, data in inputs(out, samples, tmp, record):
                entry = tarfile.TarInfo(name)
                entry.size = len(data)
                entry.mode = 0o755 if name == 'isolated' or '/bin/' in name else 0o644
                output.addfile(entry, io.BytesIO(data))
        check((tmp / 'bundle').stat().st_size <= 20 << 20, 'isolated archive exceeds memory budget')
        (tmp / 'bundle').replace(archive)
    return archive


def check_run(text, fixture):
    lines = text.splitlines()
    check(lines.count('FIXTURE ONLY') == int(fixture) and lines.count('bundle.tar: OK') == 1 and
          lines.count('CMCC_S1_ISOLATED_OK') == 1, 'unexpected isolated test environment or result')
    matches = re.findall(r'^(negative|positive)\.pcm hits=(\d+) audioMs=(\d+) elapsedUs=(\d+) maxAckLagUs=(\d+)$', text, re.M)
    check([(x[0], x[1]) for x in matches] == [('negative', '0'), ('positive', '1'), ('positive', '1')], 'KWS mismatch')
    check(all(0 < int(x[2])*1000 - 17000 <= int(x[3]) and int(x[4]) < 1024000 for x in matches), 'KWS fell behind')
    for proc in ('cmcc-sserverd', 'cmcc-kws'):
        rows = re.findall(rf'^{proc} anonKiB=(\d+) peakRssKiB=(\d+) threads=1$', text, re.M)
        check(len(rows) == 1 and 0 < int(rows[0][0]) <= int(rows[0][1]) <= (2048 if proc == 'cmcc-sserverd' else 65536),
              'unexpected isolated process memory')
    cpu, = re.findall(r'^KWS cpuUs=([1-9]\d*)$', text, re.M)
    return dict(audioMs=sum(int(x[2]) for x in matches), cpuUs=int(cpu), maxAckLagUs=max(int(x[4]) for x in matches))


def usb_target(get=read_status):
    security = get('security')
    check(security['usb'] is True and security['sshRunning'] is True and security['ssh'] in ('usb', 'any'),
          'requires an authorized SSH connection over the S1 USB management link')
    state = get('state')
    firmware = get('firmware-status')
    check(state['model'] == 'CMCC-S1' and state['usbIP'] == USB_ADDRESS and firmware['bootMode'] == 'nand' and
          state['version'] == firmware['upgrade']['installedVersion'] and
          firmware['partitions'] == {'boot': 15 << 20, 'system': 98 << 20, 'data': 107 << 20},
          'expected a running CMCC-S1 NAND system')


def run(out, samples, builder, volume, usb=False):
    if usb:
        usb_target()
    archive = pack(out, samples, builder, volume)
    script = (HERE / 'isolated.sh').read_text()
    sha = digest(archive)
    # Use the actual target BusyBox to verify the stdin transport and cleanup.
    bb = '/build/cmcc-s1/target/bin/busybox'
    command = ['docker', 'run', '-i', '--rm', '--platform', 'linux/arm64', '--network', 'none', '--memory=224m',
               '--tmpfs', '/tmp:rw,exec,size=56m', '-v', f'{volume}:/build:ro', builder,
               bb, 'sh', '-ec', f'mkdir /applets; {bb} --install -s /applets; export PATH=/applets; '
               'sh -c "$1" sh --fixture "$2"; test -z "$(ls -A /tmp)"', 'sh', script, sha]
    with archive.open('rb') as stream:
        proc = subprocess.run(command, stdin=stream, capture_output=True, text=True, timeout=70)
    print(proc.stdout, end='')
    if proc.returncode:
        sys.exit(f'Isolated smoke test failed ({proc.returncode}): {proc.stderr[-500:]}')
    print('S1 fixture', check_run(proc.stdout, True))
    print(sha, archive, flush=True)
    if usb:
        usb_target()
        command = ['ssh', '-T', '-b', '192.168.78.2', '-o', 'ConnectTimeout=8', '-o', 'ForwardAgent=no',
                   '-o', 'ClearAllForwardings=yes', f'root@{USB_ADDRESS}', f'set -- {sha}\n{script}']
        with archive.open('rb') as stream:
            result = subprocess.run(command, stdin=stream, stdout=subprocess.PIPE, text=True, timeout=100, check=True)
        print(result.stdout, end='')
        print('S1 USB', check_run(result.stdout, False))


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('out', type=Path)
    parser.add_argument('samples', type=Path)
    parser.add_argument('builder')
    parser.add_argument('volume')
    parser.add_argument('--usb', action='store_true', help='also run on the attached S1 via existing USB SSH')
    args = parser.parse_args()
    try:
        run(args.out, args.samples, args.builder, args.volume, args.usb)
    except (OSError, ValueError, KeyError, TypeError, subprocess.SubprocessError) as error:
        sys.exit(f'S1 isolated test failed: {error}')
