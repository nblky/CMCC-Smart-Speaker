# SPDX-License-Identifier: GPL-2.0-only
"""Boot two kernel builds against the exact same userland and QEMU overlay."""
import gzip
import hashlib
import json
from pathlib import Path
import re
import shutil
from statistics import median
import struct
import tempfile

import ram_pair
from usb import check


LABELS = ('previous', 'current')
LOGS = {'kernel-inputs.json', *(f'kernel-{label}-{n}.log' for label in LABELS for n in (1, 2, 3))}
IMAGES = {'board': 'images/boot.img', 'trial': 'trial/images/boot-ram.img', 'virt': 'virt/Image'}


def describe(data, variant, release):
    if variant != 'virt':
        magic, length = struct.unpack_from('<8sI', data)
        page = struct.unpack_from('<I', data, 36)[0]
        check(magic == b'ANDROID!' and page == 2048 and 0 < length <= len(data)-page, 'bad boot payload')
        data = data[page:page+length]
        raw = gzip.decompress(data)
    else:
        raw = data
    footprint = struct.unpack_from('<Q', raw, 16)[0]
    check(raw[56:60] == b'ARMd' and len(raw) <= footprint <= 32 << 20, 'invalid ARM64 Image size')
    suffix = '' if variant == 'board' else '-' + variant
    banners = re.findall(rb'Linux version ' + re.escape((release + suffix).encode()) + rb' [^\x00\n]+ #[0-9]+ [^\x00\n]+', raw)
    check(len(banners) == 1, 'wrong kernel banner')
    return dict(bytes=len(data), unpacked=len(raw), imageSize=footprint, sha256=hashlib.sha256(data).hexdigest(),
                banner=banners[0].decode().rstrip())


def inputs(root, record):
    kernel = record['candidate']['kernel']
    result = dict(version=record['candidate']['version'], release=kernel)
    for key, path in IMAGES.items():
        data = (root / path).read_bytes()
        check(hashlib.sha256(data).hexdigest() == record['sha256'][path], f'kernel image changed: {path}')
        result[key] = describe(data, key, kernel)
    return result


def run(out, logs, previous, candidate, hashes):
    from acceptance import digest
    from check_release import evidence
    from verify import boot
    prior = json.loads((evidence(previous) / 'results.json').read_text())
    before = inputs(previous, prior)
    after = inputs(out, dict(candidate=candidate, sha256=hashes))
    check(before['release'] == after['release'] and before['virt']['sha256'] != after['virt']['sha256'],
          'expected distinct builds of the same kernel release')
    rootfs = hashes[ram_pair.ROOTFS]
    with tempfile.TemporaryDirectory(dir=out) as tmp:
        for label, root in zip(LABELS, (previous, out)):
            stage = Path(tmp) / label
            (stage / 'virt').mkdir(parents=True)
            (stage / 'rootfs').symlink_to((out / 'rootfs').resolve())
            for name in ('Image', 'mixer', 'put', 'pace.so'):
                source = root if name == 'Image' else out
                (stage / 'virt' / name).symlink_to((source / 'virt' / name).resolve())
        for n in (1, 2, 3):
            for label in (LABELS if n % 2 else reversed(LABELS)):
                stage = Path(tmp) / label
                boot(stage, 'ram', None, None, suffix='-steady')
                shutil.copyfile(stage / 'virt/ram-steady.log', logs / f'kernel-{label}-{n}.log')
    check(digest(out / ram_pair.ROOTFS) == rootfs and digest(previous / 'virt/Image') == before['virt']['sha256'],
          'kernel comparison inputs changed during boot')
    (logs / 'kernel-inputs.json').write_text(json.dumps(dict(previous=before, current=after, rootfs=rootfs),
                                                       indent=2) + '\n')


def sample(text, banner):
    # The release string alone is identical in both builds. Check the full
    # build banner and sizes printed by the booted kernel before /init.
    check(text.count(banner + '\n') == 1, 'kernel comparison banner mismatch')
    rows = re.findall(r'Memory: \d+K/262144K available \((\d+)K kernel code, (\d+)K rwdata, (\d+)K rodata, '
                      r'\d+K init, (\d+)K bss, (\d+)K reserved, 0K cma-reserved\)', text)
    check(len(rows) == 1 and all(0 < int(n) < 262144 for n in rows[0]), 'bad kernel memory line')
    code, rw, ro, bss, reserved = map(int, rows[0])
    return dict(kernelSectionsKiB=code + rw + ro + bss, reservedKiB=reserved, **ram_pair.steady_sample(text))


def summarize(out, logs, record):
    data = json.loads((logs / 'kernel-inputs.json').read_text())
    current = inputs(out, record)
    old = data['previous']
    check(data['current'] == current and old['release'] == current['release'] and
          old['virt']['sha256'] != current['virt']['sha256'] and data['rootfs'] == record['sha256'][ram_pair.ROOTFS],
          'wrong kernel comparison inputs')
    result = {}
    for label in LABELS:
        group = data[label]
        runs = []
        for n in (1, 2, 3):
            text = (logs / f'kernel-{label}-{n}.log').read_text(errors='replace')
            ram_pair.sample(text, ram_pair.baseline(record))
            runs.append(sample(text, group['virt']['banner']))
        check(len({row['kernelSectionsKiB'] for row in runs}) == 1, 'kernel sections changed across boots')
        result[label] = dict(version=group['version'], board=group['board'], trial=group['trial'], runs=runs,
                             median={k: median(row[k] for row in runs) for k in runs[0]})
    return result
