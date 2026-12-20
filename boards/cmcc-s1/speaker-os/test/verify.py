#!/usr/bin/env python3
# SPDX-License-Identifier: GPL-2.0-only
"""Verify the packed S1 NAND filesystem and full XZ archive with a 256 MiB virt VM."""
import argparse
import gzip
import hashlib
import json
from pathlib import Path
import re
import runpy
import stat
import struct
import subprocess
import tarfile

from newc import archive
from usb import check_services
from capture_watch import guest_watch

BENCHMARKS = ('mixer-bench', 'web-bench')


def mic_stages(text):
    if text.splitlines().count('S1-OS trial mic open and closed, media remained muted') != 1:
        raise ValueError('incomplete trial microphone cycle')
    rows = re.findall(r'^S1-MIC-API (\S+) (\S+) (.+)$', text, re.M)
    if len(rows) != 20 or [row[0] for row in rows] != ['open'] * 10 + ['closed'] * 10:
        raise ValueError('missing or repeated trial mic snapshot')
    result = {}
    for stage in ('open', 'closed'):
        replies = {path: json.loads(body) for name, path, body in rows if name == stage}
        if len(replies) != 10:
            raise ValueError('duplicate microphone snapshot endpoint')
        result[stage] = check_services(replies.__getitem__, True, trial_mic=stage)
    return result


def recovery_payload(folder):
    recovery = (folder / 'recovery.img').read_bytes()
    checker = Path(__file__).resolve().parents[2] / 'recovery/check-recovery.py'
    runpy.run_path(str(checker))['check'](recovery, 'CMCC-S1-REC-v3')
    kernel, _, ramdisk, _, _, _, _, page = struct.unpack_from('<8I', recovery, 8)
    start = page + kernel + (-kernel % page)
    payload = recovery[start:start + ramdisk]
    if payload != (folder / 'recovery.cpio.gz').read_bytes():
        raise SystemExit('Recovery ramdisk mismatch')
    return payload


def overlay(out, mode, label, folder, package):
    stage = out / 'virt'
    data, add = archive()

    if mode in ('nand', 'install'):
        add('s1-layout', stat.S_IFREG | 0o600, Path(__file__).with_name('nand-layout').read_bytes())
    if mode == 'nand':
        add('stage-space.sh', stat.S_IFREG | 0o600, Path(__file__).with_name('stage-space.sh').read_bytes())
        add('stage-size', stat.S_IFREG | 0o600, str(package.stat().st_size).encode())
        for directory in ('bin', 'lib', 'dev', 'proc', 'sys', 'mnt'):
            add(directory, stat.S_IFDIR | 0o755)
        add('dev/console', stat.S_IFCHR | 0o600, device=(5, 1))
        add('lib64', stat.S_IFLNK | 0o777, b'lib')
        for name in ('bin/busybox', 'ubiattach', 'ubimkvol', 'lib/ld-linux-aarch64.so.1', 'lib/libc.so.6', 'lib/libresolv.so.2'):
            add(name, stat.S_IFREG | 0o755, (stage / name).read_bytes())
        if (folder / 'recovery.img').is_file():
            recovery_payload(folder)
            add('recovery-header', stat.S_IFREG | 0o600, (folder / 'recovery.img').read_bytes()[:2048])
    # The extra archive is QEMU-only. It has no effect on either packaged image.
    if mode in ('recovery', 'install'):
        payload = recovery_payload(folder)
        add('dev/console', stat.S_IFCHR | 0o600, device=(5, 1))
        if mode == 'install':
            add('s1-test', stat.S_IFDIR | 0o755)
            add('s1-test/ubimkvol', stat.S_IFREG | 0o755, (stage / 'ubimkvol').read_bytes())
            with tarfile.open(package, 'r|gz') as archive_file:
                entry = archive_file.next()
                if not entry or entry.name != 'manifest.json' or not entry.isfile() or entry.size > 4096:
                    raise SystemExit('Missing package manifest')
                raw = archive_file.extractfile(entry).read()
            add('s1-test/id', stat.S_IFREG | 0o600, hashlib.sha256(raw).hexdigest().encode())
            add('s1-test/version', stat.S_IFREG | 0o600, json.loads(raw)['version'].encode())
        add('s1-test/init' if mode == 'install' else 's1-test', stat.S_IFREG | 0o755,
            Path(__file__).with_name(mode).read_bytes())
        add('package.tar.gz', stat.S_IFREG | 0o600, package.read_bytes())
    else:
        payload = b''
        if mode in ('ram', *BENCHMARKS):
            payload = (out / 'rootfs/rootfs.cpio.xz').read_bytes()
        elif mode == 'trial':
            payload = (out / 'trial/rootfs.cpio.xz').read_bytes()
            add('run/key-test', stat.S_IFREG | 0o755, (stage / 'keys').read_bytes())
            if label in ('peer-sendspin', 'peer-esphome'):
                add('peer', stat.S_IFREG | 0o755, (stage / 'peer').read_bytes())
                add('peer-test', stat.S_IFREG | 0o755, Path(__file__).with_name('peer-test').read_bytes())
        # Let the real RAM /init mount devtmpfs and run our guest-only /sbin/init.
        # This preserves rdinit=/init, which the production Web API uses to detect RAM.
        entry = 's1-test' if mode == 'nand' else 'sbin/init'
        add(entry, stat.S_IFREG | 0o755, Path(__file__).with_name('init').read_bytes())
        if mode in BENCHMARKS:
            add('run/' + mode, stat.S_IFREG | 0o755, Path(__file__).with_name(mode).read_bytes())
        add('probe', stat.S_IFREG | 0o755, Path(__file__).with_name('probe').read_bytes())
        curve = Path(__file__).resolve().parents[4] / 'services/cmcc-sserverd/tests/fixtures/s1-volume.csv'
        add('volume.csv', stat.S_IFREG | 0o600, curve.read_bytes())
        for name in ('pace.so', 'put', 'mixer'):
            add(name, stat.S_IFREG | 0o755, (stage / name).read_bytes())
    add('TRAILER!!!', 0)
    initrd = stage / f'{label}.cpio'
    initrd.write_bytes(payload + (bytes(-len(payload) % 4) + data if mode in ('recovery', 'install')
                                  else gzip.compress(data, compresslevel=1, mtime=0)))
    return initrd


def boot(out, mode, folder, package, suffix='', memory=256):
    label = mode + suffix
    init = '/init' if mode in ('trial', 'ram', *BENCHMARKS) else (
        '/s1-test/init' if mode == 'install' else '/s1-test')
    cmdline = f'console=ttyAMA0 rdinit={init} rootfstype=ramfs panic=-1 cmcc_test={mode}'
    cmd = ['qemu-system-aarch64', '-M', 'virt', '-cpu', 'cortex-a53', '-smp', '4', '-m', f'{memory}M',
           '-monitor', 'none', '-nic', 'none', '-nographic', '-no-reboot',
           '-kernel', out / 'virt/Image', '-initrd', overlay(out, mode, label, folder, package)]
    if mode in ('trial', 'ram', 'nand', *BENCHMARKS):
        cmdline += ' snd_dummy.id=CMCCS1'
    if label == 'ram-steady':
        cmdline += ' cmcc_steady=1'
    if label in ('trial-mic', 'trial-watch'):
        cmdline += ' cmcc_mic_probe=1'
    if label == 'trial-watch':
        cmdline += ' cmcc_watch=1'
    if mode in ('nand', 'install'):
        cmdline += ' nandsim.parts=128,16,16,128,120,784,856 nandsim.id_bytes=0xec,0xda,0x10,0x95,0x44'
        if suffix == '-bad-data':
            # Two synthetic bad PEBs inside data [1192, 2048). The USB
            # boot log shows their count, not their physical positions.
            cmdline += ' nandsim.badblocks=1192,1600'
    if mode == 'install':
        cmdline += ' cmcc_s1_recovery=1'
    if mode == 'nand':
        cmdline += ' root=ubi0:rootfs'
        image = str(out / 'images/system.ubi').replace(',', ',,')
        cmd.extend(['-drive', f'if=none,file={image},format=raw,readonly=on,id=input',
                    '-device', 'virtio-blk-device,drive=input'])
    log = out / f'virt/{label}.log'
    with log.open('wb') as stream:
        proc = subprocess.run(cmd + ['-append', cmdline], stdin=subprocess.DEVNULL,
                              stdout=stream, stderr=subprocess.STDOUT, timeout={'install': 360, 'mixer-bench': 780}.get(mode, 150))
    lines = log.read_text(errors='replace').splitlines()
    if proc.returncode or 'CMCC_S1_OS_OK' not in lines or any('oom-kill:' in line for line in lines):
        print('\n'.join(lines[-45:]))
        raise SystemExit(f'{mode} verification failed. See {log}')
    if mode in BENCHMARKS:
        return
    if mode not in ('recovery', 'install'):
        responses = {}
        for line in lines:
            if line.startswith('S1-GUEST-API '):
                _, path, body = line.split(' ', 2)
                responses[path] = json.loads(body)
        status = check_services(responses.__getitem__, mode == 'trial')
        if label in ('trial-mic', 'trial-watch'):
            print('Trial microphone checks', mic_stages('\n'.join(lines)))
        if label == 'trial-watch':
            print('S1 capture and primary detector progress', guest_watch('\n'.join(lines)))
        firmware = responses['firmware-status']
        if mode == 'nand':
            upgrade = firmware['upgrade']
            if (firmware['bootMode'] != 'nand' or not firmware['settingsPersistent'] or
                    firmware['partitions'] != {'boot': 15 << 20, 'system': 98 << 20, 'data': 107 << 20} or
                    upgrade['installReady'] != (folder / 'recovery.img').is_file() or
                    not 0 < upgrade['stageFreeBytes'] <= 107 << 20):
                raise SystemExit(f'Bad simulated NAND status: {firmware}')
            minimum = package.stat().st_size + (4 << 20)
            available = upgrade['stageFreeBytes']
            expected = (f'CMCC-S1 boot=nand data=ubifs minimumStageBytes={minimum} '
                        f'actualStageFreeBytes={available} stageSpaceReady=true')
            if lines.count(expected) != 1 or available < minimum or 'FIXTURE ONLY' not in lines:
                raise SystemExit('S1 df and firmware data capacity checks disagree')
            print('NAND data available bytes', available, 'verified against BusyBox df')
        elif (firmware['bootMode'] != 'ram' or firmware['partitions'] or
              firmware['upgrade']['installReady'] or firmware['upgrade']['recoveryRequired'] or
              'stageFreeBytes' in firmware['upgrade'] or (mode == 'trial' and firmware['settingsPersistent'])):
            raise SystemExit(f'Bad simulated RAM status: {firmware}')
        print(f'{mode} guest Web API OK', status)
    print(label, *[line for line in lines if line.startswith(('S1-OS', 'CMCC KWS', 'CMCC_S1_OS_OK'))], sep='\n', flush=True)


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('out', type=Path)
    parser.add_argument('--mode', choices=('ram', 'nand', 'recovery', 'trial', 'trial-mic', 'trial-watch', 'trial-lowmem', 'install', 'cross', 'bad-data'))
    parser.add_argument('--previous-recovery', type=Path)
    parser.add_argument('--previous-package', type=Path)
    args = parser.parse_args()
    current = args.out / 'upgrade'
    package = current / 'CMCC-S1-speaker-os-web-upgrade.tar.gz'
    if args.mode == 'bad-data':
        from nand_health import verify_bad_data
        for mode in ('nand', 'install'):
            boot(args.out, mode, current, package, '-bad-data')
            verify_bad_data((args.out / f'virt/{mode}-bad-data.log').read_text(errors='replace'), mode)
    elif args.mode in ('trial-mic', 'trial-watch'):
        boot(args.out, 'trial', current, package, args.mode[5:], memory=224)
    elif args.mode == 'trial-lowmem':
        # virt does not reserve the S1's 16 MiB HW ROM or 3 MiB secure monitor.
        # Leave additional margin for hardware drivers and unmodelled services.
        boot(args.out, 'trial', current, package, '-224m', memory=224)
    elif args.mode == 'cross':
        if not args.previous_recovery or not args.previous_package:
            parser.error('cross requires both previous inputs')
        if (recovery_payload(args.previous_recovery) == recovery_payload(current)
                or args.previous_package.read_bytes() == package.read_bytes()):
            parser.error('expected different Recovery and package inputs')
        for mode in ('recovery', 'install'):
            boot(args.out, mode, args.previous_recovery, package, '-old-recovery')
            boot(args.out, mode, current, args.previous_package, '-old-package')
    else:
        for mode in [args.mode] if args.mode else ['ram', 'nand']:
            boot(args.out, mode, current, package)
