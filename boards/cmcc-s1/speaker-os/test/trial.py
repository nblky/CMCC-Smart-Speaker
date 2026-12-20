#!/usr/bin/env python3
# SPDX-License-Identifier: GPL-2.0-only
"""Build and verify only the S1 NAND-free, muted RAM trial."""
import argparse
import gzip
import hashlib
from pathlib import Path
import re
import stat
import struct
import subprocess
import sys

from newc import archive
from radio_package import check_modules

BOARD = Path(__file__).resolve().parents[2]


def require(condition, message):
    if not condition:
        raise ValueError(f'Trial image: {message}')


def startup_archive(out):
    # Keep the trial settings and manual hardware check outside production rootfs.
    data, add = archive()
    script = BOARD / 'speaker-os/S47cmcc-trial'
    add('etc/init.d/' + script.name, stat.S_IFREG | 0o755, script.read_bytes())
    add('usr/bin/cmcc-s1-check', stat.S_IFREG | 0o755, Path(__file__).with_name('hardware.sh').read_bytes())
    if (out / 'kernel/radio.sha256').is_file():
        # The trial has its own release and ephemeral signing key. Override
        # only the three modules, never the system rootfs or the NAND config.
        for name in ('aic8800_bsp.ko', 'aic8800_fdrv.ko', 'aic8800_btlpm.ko'):
            add('lib/modules/' + name, stat.S_IFREG | 0o644,
                (out / 'trial/kernel/modules' / name).read_bytes())
    add('TRAILER!!!', 0)
    return data


def build(out):
    trial = out / 'trial'
    ramdisk = trial / 'rootfs.cpio.xz'
    ramdisk.write_bytes((out / 'rootfs/rootfs.cpio.xz').read_bytes() + gzip.compress(startup_archive(out), mtime=0))
    subprocess.run([sys.executable, BOARD / 'make-images.py', trial, '--ram-rootfs', ramdisk], check=True)


def verify(out, check_digest=True):
    trial = out / 'trial'
    config = (trial / 'kernel/.config').read_text()
    release = (trial / 'kernel/kernel.release').read_text().strip()
    require(re.fullmatch(r'7\.3\.\d+-cmcc-s1-trial', release), 'unexpected kernel')
    require(not re.search(r'^CONFIG_(MTD_NAND_MESON|MTD_NAND_NANDSIM|MTD_UBI|UBIFS_FS)=[ym]$',
                          config, re.MULTILINE), 'NAND support present')
    if (out / 'kernel/radio.sha256').is_file():
        radio = trial / 'kernel'
        require('CONFIG_MODULE_SIG_FORCE=y\n' in config and 'CONFIG_MODULES=y\n' in config,
                'missing mandatory module signature check')
        subprocess.run(['shasum', '-a', '256', '-c', 'radio.sha256'], cwd=radio, check=True)
        check_modules(radio, radio / 'modules')
        for path in (radio / 'firmware').glob('*/*'):
            require(path.read_bytes() == (out / 'kernel' / path.relative_to(radio)).read_bytes(),
                    'trial firmware differs from system')
    else:
        require('CONFIG_MODULES=y\n' not in config, 'unexpected stock trial modules')
    for symbol in ('RD_XZ', 'RD_GZIP', 'USB_CONFIGFS_NCM', 'SND_MESON_AXG_SOUND_CARD', 'KEYBOARD_ADC', 'RTW88_8723DS'):
        require(f'CONFIG_{symbol}=y\n' in config, f'missing {symbol}')
    image = (trial / 'images/boot-ram.img').read_bytes()
    require(image[:8] == b'ANDROID!' and 2048 < len(image) <= 48 << 20, 'bad header or oversized image')
    if check_digest:
        expected = (trial / 'images/SHA256SUMS').read_text().split()
        require(expected == [hashlib.sha256(image).hexdigest(), 'boot-ram.img'], 'unexpected image digest')
    kernel = (trial / 'kernel/Image.gz').read_bytes()
    require(b'Linux version ' + release.encode() + b' ' in gzip.decompress(kernel), 'trial kernel banner mismatch')
    dtb = (trial / 'kernel/meson-axg-cmcc-s1.dtb').read_bytes()
    require(len(dtb) <= 0x40000 and dtb.startswith(b'\xd0\x0d\xfe\xed') and b'cmcc,cmcc-s1\0' in dtb, 'wrong DTB')
    require(dtb == (out / 'images/linux.dtb').read_bytes(), 'trial and system DTBs differ')
    ramdisk = (trial / 'rootfs.cpio.xz').read_bytes()
    system = (out / 'rootfs/rootfs.cpio.xz').read_bytes()
    require(system.startswith(b'\xfd7zXZ\0') and ramdisk.startswith(system), 'mismatched rootfs')
    require(gzip.decompress(ramdisk[len(system):]) == startup_archive(out), 'wrong trial startup settings')
    require(image[64:576].rstrip(b'\0') == b'console=ttyAML0,115200 earlycon panic=5 rdinit=/init rootfstype=ramfs',
            'bad boot arguments')
    k, addr, r, ram_addr, d, dtb_addr, tags, page = struct.unpack_from('<8I', image, 8)
    require((addr, ram_addr, dtb_addr, tags, page) == (0x02000000, 0x01000000, 0x00F00000, 0x100, 2048),
            'wrong address or page')
    require((k, r, d) == (len(kernel), len(ramdisk), len(dtb)), 'wrong payload sizes')
    pos = page
    for payload in (kernel, ramdisk, dtb):
        require(image[pos:pos+len(payload)] == payload, 'payload mismatch')
        pos += len(payload) + (-len(payload)) % page
    require(pos == len(image), 'wrong padding')
    print(f'{release}: {len(image)/(1<<20):.2f} MiB, no NAND driver, no UBI, boot payloads verified')
    return image, dtb


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('out', type=Path)
    parser.add_argument('--check-only', action='store_true')
    args = parser.parse_args()
    if not args.check_only:
        build(args.out)
    verify(args.out, check_digest=args.check_only)
