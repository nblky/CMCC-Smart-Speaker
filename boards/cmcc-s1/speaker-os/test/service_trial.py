#!/usr/bin/env python3
# SPDX-License-Identifier: GPL-2.0-only
"""Test an ephemeral S1 service bundle on a NIC-less RAM-only QEMU guest."""
import argparse
import gzip
import hashlib
import os
import re
from pathlib import Path
import shutil
import stat
import subprocess
import tempfile

import service_cold
from newc import archive
from usb import check

HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[3]


LOGS = {'service-trial.log', 'verified-services.log'}


def key_transitions(guest):
    # Verify the same gateway accepted the real key owner after every switch,
    # including failed activation, rollback and return to embedded services.
    check(': not found' not in guest, 'missing command in service test')
    rows = re.findall(r'^S1-CHECK-KEYS gateway=([1-9]\d+) rust=([1-9]\d+) exe=(/\S+) levels=33,42,33$', guest, re.M)
    slots = ['embedded', 'a', 'a', 'b', 'b', 'a', 'embedded']
    expected = ['/usr/bin/cmcc-sserverd' if slot == 'embedded' else f'/run/cmcc-service/{slot}/cmcc-sserverd'
                for slot in slots]
    check(guest.count('S1-CHECK-KEYS ') == len(slots) and [row[2] for row in rows] == expected and
          len({row[0] for row in rows}) == 1 and len({row[1] for row in rows}) == len(slots) and
          all(web != rust for web, rust, _ in rows), 'S1 key owner or volume mismatch across service switches')
    return slots


def evidence(logs, record):
    guest = (logs / 'service-trial.log').read_text(errors='replace')
    host = (logs / 'verified-services.log').read_text()
    check('cmcc_test=service' in guest and 'K/229376K available' in guest and 'Kernel panic' not in guest
          and 'oom-kill:' not in guest and 'S1-OS verified 256 MiB disposable NAND' in guest, 'invalid service guest')
    check(host.splitlines().count('RAM filesystem SHA256 ' + record['sha256']['rootfs/rootfs.cpio.xz']) == 1,
          'service trial rootfs mismatch')
    for name in ('/usr/bin/cmcc-web', '/usr/bin/cmcc-sserverd'):
        check(guest.splitlines().count(record['installed'][name] + '  ' + name) == 1, 'service input changed')
    expected = [
        'trailing data or read failure', 'invalid service version or stale sequence',
        'S1 invalid bundle and stale sequence rejected before activation',
        'Verified cmcc-s1 s1-trial sequence=2 files=6',
        'S1 verified Rust and Vue switched with existing gateway',
        'S1 failed health check and restoration of embedded Rust and Vue OK',
        'health approval does not match bundle', 'Committed cmcc-s1 s1-trial sequence=2',
        'invalid service version or stale sequence', 'Verified cmcc-s1 s1-trial sequence=2 files=6',
        'S1 approved bundle persisted across UBIFS remount, partial successor ignored, noexec preserved',
        'S1_SERVICE_TRIAL_OK',
    ]
    integrated = 'S1 default system without a key kept embedded services and allocated no slot'
    selector = integrated in guest
    if selector:
        expected[-1:-1] = [integrated, 'S1 accepted service sequence=2',
            'S1 killed trial automatically restored confirmed Rust and Vue', 'S1 accepted service sequence=3',
            'S1 selected service b', 'S1 init restored newest service after fresh tmpfs and UBIFS remount, partial slot ignored',
            'S1 selected service a', 'S1 init rejected corrupt current and preserved sequence floor on rollback',
            'S1 selected service embedded',
            'S1 init restored embedded services after loss of both packages, gateway PID and volume preserved']
    version = record['candidate']['version'].split('-s1rust.')[-1]
    if version.isdigit() and int(version) >= 15:
        check(selector, 'missing integrated service selector test')
    check([s for s in guest.splitlines() if s in expected] == expected, 'service trial incomplete')
    amount, = re.findall(r'^Built fixture s1-trial sequence=2 bytes=(\d+) keyId=[0-9a-f]{64}$', host, re.M)
    verifier, = re.findall(r'^Temporary verifier bytes (\d+)$', host, re.M)
    check(0 < int(amount) < 2 << 20 and int(verifier) > 0, 'service trial sizes')
    report = dict(testPackageBytes=int(amount), temporaryVerifierBytes=int(verifier))
    if version.isdigit() and int(version) >= 16:
        report['keyOwners'] = key_transitions(guest)
    if selector:
        used, = re.findall(r'^S1 active slot tmpfs usedKiB=(\d+)$', guest, re.M)
        check(500 < int(used) < 1200 and 'service updates disabled without an OS trust key' in guest and
              'service package digest mismatch' in guest, 'wrong service memory or policy')
        report['activeSlotKiB'] = int(used)
    return report


def trial(out, builder, volume, cold=False):
    web = ROOT / 'app/webui'
    rust = out.parent / 'sserverd/cmcc-sserverd'
    ram = out / 'rootfs/rootfs.cpio.xz'
    with tempfile.TemporaryDirectory(dir=out) as tmp:
        tmp = Path(tmp)
        gateway = tmp / 'cmcc-web'
        with gateway.open('wb') as f:
            subprocess.run(['docker', 'run', '--rm', '--platform', 'linux/arm64', '--network', 'none',
                            '-v', volume + ':/build:ro', builder, 'cat', '/build/cmcc-s1/target/usr/bin/cmcc-web'],
                           stdout=f, check=True)
        shutil.copytree(ROOT / 'app/speaker-ui/dist', tmp / 'ui')
        # Different content lets the test detect a stale gateway asset path.
        with (tmp / 'ui/index.html').open('ab') as f:
            f.write(b'\n<!-- CMCC-SERVICE-TRIAL -->\n')
        subprocess.run(['go', 'run', './cmd/cmcc-service', 'fixture', '--gateway', gateway, '--version', 's1-trial',
                        '--sequence', '2', '--rust', rust, '--ui', tmp / 'ui', '--bundle', tmp / 'candidate.pkg',
                        '--test-public-out', tmp / 'test.pub', '--test-successor', tmp / 'next.pkg'], cwd=web, check=True)
        subprocess.run(['go', 'build', '-trimpath', '-ldflags=-s -w -buildid=', '-o', tmp / 'verifier',
                        './cmd/cmcc-service'], cwd=web, check=True,
                       env={**os.environ, 'GOOS': 'linux', 'GOARCH': 'arm64', 'CGO_ENABLED': '0'})
        overlay, add = archive()
        add('sbin/init', stat.S_IFREG | 0o755, (HERE / 'service-trial').read_bytes())
        for name, tool in [('key-test', 'keys'), ('mixer', 'mixer')]:
            add(name, stat.S_IFREG | 0o755, (out / 'virt' / tool).read_bytes())
        curve = ROOT / 'services/cmcc-sserverd/tests/fixtures/s1-volume.csv'
        add('volume.csv', stat.S_IFREG | 0o600, curve.read_bytes())
        for name in ('candidate.pkg', 'next.pkg', 'test.pub', 'verifier'):
            add(name, stat.S_IFREG | (0o700 if name == 'verifier' else 0o600), (tmp / name).read_bytes())
        add('s1-layout', stat.S_IFREG | 0o600, (HERE / 'nand-layout').read_bytes())
        add('TRAILER!!!', 0)
        initrd = tmp / 'test.cpio'
        with initrd.open('wb') as f:
            with ram.open('rb') as source:
                shutil.copyfileobj(source, f)
            f.write(bytes(-f.tell() % 4))
            f.write(gzip.compress(overlay, compresslevel=1, mtime=0))
        log = out / 'service-trial.log'
        with log.open('wb') as stream:
            result = subprocess.run(['qemu-system-aarch64', '-M', 'virt', '-cpu', 'cortex-a53', '-smp', '4',
                                     '-m', '224M', '-monitor', 'none', '-nic', 'none', '-nographic', '-no-reboot',
                                     '-kernel', out / 'virt/Image', '-initrd', initrd, '-append',
                                     'console=ttyAMA0 rdinit=/init rootfstype=ramfs root=ubi0:rootfs panic=-1 cmcc_test=service snd_dummy.id=CMCCS1 '
                                     'nandsim.parts=128,16,16,128,120,784,856 nandsim.id_bytes=0xec,0xda,0x10,0x95,0x44'],
                                    stdin=subprocess.DEVNULL, stdout=stream, stderr=subprocess.STDOUT, timeout=90)
        text = log.read_text(errors='replace')
        if (result.returncode or text.splitlines().count('S1_SERVICE_TRIAL_OK') != 1 or 'Kernel panic' in text
                or 'oom-kill:' in text or hashlib.sha256(rust.read_bytes()).hexdigest() not in text
                or hashlib.sha256(gateway.read_bytes()).hexdigest() not in text):
            raise SystemExit('\n'.join(text.splitlines()[-35:]) + f'\nFailed S1 service trial, see {log}')
        print('Verified ADC owner changes', key_transitions(text))
        if cold:
            service_cold.run(out, tmp)
        print('RAM filesystem SHA256', hashlib.sha256(ram.read_bytes()).hexdigest())
        print('Temporary verifier bytes', (tmp / 'verifier').stat().st_size)
        print('\n'.join(row for row in text.splitlines() if row.startswith(('S1 ', 'S1_SERVICE_', 'Verified', 'Committed'))))


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('out', type=Path)
    parser.add_argument('builder')
    parser.add_argument('volume')
    parser.add_argument('--cold', action='store_true', help='also boot five fresh VMs with one simulated data volume')
    args = parser.parse_args()
    trial(args.out.resolve(), args.builder, args.volume, cold=args.cold)
