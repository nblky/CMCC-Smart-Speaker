#!/usr/bin/env python3
# SPDX-License-Identifier: GPL-2.0-only
"""Boot five independent S1 guests. Pass only simulated data from one guest to the next."""
import gzip
import hashlib
from pathlib import Path
import re
import shutil
import stat
import subprocess

from newc import archive
from usb import check

HERE = Path(__file__).resolve().parent
PHASES = {'initial': 'b', 'latest': 'b', 'rollback': 'a', 'embedded': 'embedded', 'repeat': 'embedded'}
LOGS = {f'cold-{phase}.log' for phase in PHASES}


def checkpoint(text, phase):
    slot = PHASES[phase]
    marker = f'S1 cold phase={phase} slot={slot} floor=3 volume=33'
    lines = text.splitlines()
    check(all(term not in text for term in ('Kernel panic', 'oom-kill:', 'page allocation failure:',
                                             'UBI error:', 'UBIFS error:', 'I/O error', 'Call trace:')),
          f'kernel failure during {phase}')
    check('cmcc_test=service-cold ' in text and 'K/229376K available' in text and
          'S1-OS verified 256 MiB disposable NAND' in text and lines.count(marker) == 1 and
          lines.count('S1_COLD_OK') == 1 and lines.index(marker) < lines.index('S1_COLD_OK'),
          f'cold service boot failed: {phase}')
    transfers = 1 if phase == 'initial' else 2
    check(all(lines.count('856+0 records ' + op) == transfers for op in ('in', 'out')),
          f'incomplete data partition transfer: {phase}')
    if phase == 'initial':
        check([line for line in lines if line.startswith('S1 accepted service sequence=')] == [
            'S1 accepted service sequence=2', 'S1 accepted service sequence=3'], 'missing initial releases')
    else:
        check('S1 accepted service sequence=' not in text and
              [line for line in lines if line.startswith('S1 selected service ')] == ['S1 selected service ' + slot],
              f'wrong automatic boot choice: {phase}')
    return marker


def summarize(logs, record):
    host = (logs / 'verified-services.log').read_text()
    inputs = record['installed']
    summaries = {}
    for phase, slot in PHASES.items():
        text = (logs / f'cold-{phase}.log').read_text(errors='replace')
        marker = checkpoint(text, phase)
        for name in ('/usr/bin/cmcc-web', '/usr/bin/cmcc-sserverd'):
            check(text.splitlines().count(inputs[name] + '  ' + name) == 1, 'cold service input changed')
        check('Linux version ' + record['candidate']['kernel'] + '-virt ' in text, 'wrong cold boot kernel')
        snapshot, = re.findall(r'^' + re.escape(marker) + r' disk ([a-f0-9]{64})$', host, re.M)
        summaries[phase] = {'slot': slot, 'dataSha256': snapshot}
    return summaries


def run(out, tmp):
    # The temporary directory is private to the current fixture, including the
    # disk and public key. No pre-existing block device or disk path is accepted.
    disk = tmp / 'volume.raw'
    with disk.open('xb') as stream:
        stream.truncate(107 << 20)
    for phase in PHASES:
        payload, add = archive()
        add('sbin/init', stat.S_IFREG | 0o755, (HERE / 'service-cold').read_bytes())
        add('s1-layout', stat.S_IFREG | 0o600, (HERE / 'nand-layout').read_bytes())
        add('phase', stat.S_IFREG | 0o600, phase.encode())
        add('etc/cmcc-s1-service.pub', stat.S_IFREG | 0o444, (tmp / 'test.pub').read_bytes())
        if phase == 'initial':
            for pkg in ('candidate.pkg', 'next.pkg'):
                add(pkg, stat.S_IFREG | 0o600, (tmp / pkg).read_bytes())
        add('TRAILER!!!', 0)
        initrd = tmp / 'cold.cpio'
        with initrd.open('wb') as stream:
            with (out / 'rootfs/rootfs.cpio.xz').open('rb') as source:
                shutil.copyfileobj(source, stream)
            stream.write(bytes(-stream.tell() % 4))
            stream.write(gzip.compress(payload, compresslevel=1, mtime=0))
        logfile = out / f'cold-{phase}.log'
        with logfile.open('wb') as log:
            command = ['qemu-system-aarch64', '-M', 'virt', '-cpu', 'cortex-a53', '-smp', '4', '-m', '224M',
                       '-monitor', 'none', '-nic', 'none', '-nographic', '-no-reboot', '-kernel', out / 'virt/Image',
                       '-initrd', initrd, '-drive', 'if=none,format=raw,id=store,file=' + str(disk).replace(',', ',,'),
                       '-device', 'virtio-blk-device,drive=store,serial=s1-cold-test', '-append',
                       'console=ttyAMA0 rdinit=/init rootfstype=ramfs root=ubi0:rootfs panic=-1 '
                       'cmcc_test=service-cold snd_dummy.id=CMCCS1 nandsim.parts=128,16,16,128,120,784,856 '
                       'nandsim.id_bytes=0xec,0xda,0x10,0x95,0x44']
            subprocess.run(command, stdin=subprocess.DEVNULL, stdout=log, stderr=subprocess.STDOUT,
                           timeout=100, check=True)
        marker = checkpoint(logfile.read_text(errors='replace'), phase)
        with disk.open('rb') as stream:
            snapshot = hashlib.sha256()
            for chunk in iter(lambda: stream.read(1 << 20), b''):
                snapshot.update(chunk)
        print(marker, 'disk', snapshot.hexdigest(), flush=True)
