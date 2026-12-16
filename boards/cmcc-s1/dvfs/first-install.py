#!/usr/bin/env python3
# SPDX-License-Identifier: GPL-2.0-only
"""Pack S1 installation and TPL-only rollback for the qualified BL2/FIP revision."""
import argparse
import struct
import subprocess
import tarfile
import tempfile
from pathlib import Path
from analyze import BL301_REPLY, TPL_SIZE, require, sha, validate_fip
from nand import BLOCK, TESTED_SHA256, prepare

HERE = Path(__file__).resolve().parent
MULTIDTB = 'c4aa33ec39cbece13771abe05b1df5e7d06674870996a6f32b66fe851fdc054c'


def pack(work, name, resources, partitions, packer):
    path = work / name
    folder = work / (name + '.parts')
    folder.mkdir()
    out = work / (name + '.unpacked')
    out.mkdir()
    cfg = []
    for section, entries in (('LIST_NORMAL', resources), ('LIST_VERIFY', partitions)):
        cfg.append('[' + section + ']')
        for file, data in entries.items():
            (folder / file).write_bytes(data)
            sub, main = file.rsplit('.', 1)
            cfg.append(f'file="{file}" main_type="{main}" sub_type="{sub}"')
    (work / 'image.cfg').write_text('\n'.join(cfg) + '\n')
    subprocess.run(['docker', 'run', '--rm', '--platform', 'linux/amd64', '--network', 'none',
                    '-v', f'{packer}:/packer:ro', '-v', f'{work}:/out', '-w', '/out',
                    'debian:trixie-slim', '/bin/sh', '-ec',
                    '/packer -r image.cfg "$1.parts" "$1" && /packer -c "$1" && /packer -d "$1" "$1.unpacked"',
                    'install', name], check=True)
    actual = {p.name: p.read_bytes() for p in out.iterdir() if p.name != 'image.cfg'}
    require(actual == {**resources, **partitions}, f'{name} unpacked content differs')
    return path


def build(out, stock, dump, code, packer, version):
    bl2 = (stock / 'u-boot.bin.usb.bl2').read_bytes()
    tpl = (stock / 'u-boot.bin.usb.tpl').read_bytes()
    dtb = (stock / 'boot-multidtb.img').read_bytes()
    require(sha(dtb).hex() == MULTIDTB, 'Unexpected S1 partition layout')
    raw = dump.read_bytes()
    require(raw[:TPL_SIZE] == tpl, 'Mismatch between NAND and USB FIP')
    files, _ = prepare(bl2, raw, code.read_bytes())
    # Preserve the stock last partial page and align to the 64 KiB transfer size.
    original = raw[:(TPL_SIZE + 65535) // 65536 * 65536]
    extended = files['bl301-1488-slot0-block0.bin'] + original[BLOCK:]
    validate_fip(extended[:TPL_SIZE])
    require(sha(extended[:TPL_SIZE]).hex() == TESTED_SHA256, 'Unexpected BL301 payload')
    count = struct.unpack_from('<I', extended, BL301_REPLY + 4)[0]
    rates = [struct.unpack_from('<I', extended, BL301_REPLY + 8 + i*8)[0] for i in range(count)]
    require(rates[-4:] == [1200000000, 1296000000, 1416000000, 1488000000], 'Invalid DVFS steps')
    resources = {'DDR.USB': bl2, 'UBOOT.USB': tpl, 'platform.conf': (HERE.parent / 'platform.conf').read_bytes(), 'meson1.dtb': dtb}
    firmware = out / 'recovery-upgrade'
    with tarfile.open(out / 'release' / version / 'CMCC-S1-web-upgrade.tar.gz', 'r:gz') as update:
        for name, source in [('boot.img', firmware / 'boot.img'), ('system.ubifs', out / 'rootfs/rootfs.ubifs')]:
            require(update.extractfile(name).read() == source.read_bytes(), f'Different release {name}')
    system = (out / 'rootfs/rootfs.ubi').read_bytes()
    require(system.startswith(b'UBI#') and len(system) <= 98*1024*1024, 'Unexpected S1 system partition')
    parts = {'_aml_dtb.PARTITION': (firmware / 'linux.dtb').read_bytes(), 'boot.PARTITION': (firmware / 'boot.img').read_bytes(),
             'system.PARTITION': system, 'recovery.PARTITION': (firmware / 'recovery.img').read_bytes()}
    dest = out / 'first-install' / version
    dest.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory(dir=dest) as temp:
        work = Path(temp).resolve()
        images = [pack(work, 'CMCC-S1-First-Install-1488.img', resources, {**parts, 'tpl.PARTITION': extended}, packer),
                  pack(work, 'CMCC-S1-TPL-1200-rollback.img', resources, {'tpl.PARTITION': original}, packer)]
        sums = work / 'SHA256SUMS'
        sums.write_text(''.join(f'{sha(f.read_bytes()).hex()}  {f.name}\n' for f in images))
        for f in [*images, sums]:
            f.replace(dest / f.name)
        print('Verified S1 DVFS rates (Hz)', rates)


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    for key in ('out','stock','dump','code','packer'):
        parser.add_argument(key, type=lambda s: Path(s).resolve(strict=True))
    parser.add_argument('version')
    build(**vars(parser.parse_args()))
