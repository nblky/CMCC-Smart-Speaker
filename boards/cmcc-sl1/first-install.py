#!/usr/bin/env python3
# SPDX-License-Identifier: GPL-2.0-only
"""Reuse the verified cold loader and reader, never the old OS in the base kit."""
import argparse
import hashlib
import json
import shutil
import subprocess
import sys
import tarfile
import tempfile
import zipfile
from pathlib import Path
from cryptography.hazmat.primitives.asymmetric.ed25519 import Ed25519PublicKey


def verified_data(kit, public):
    raw = kit.read('manifest.json')
    public.verify(kit.read('manifest.sig'), raw)
    manifest = json.loads(raw)
    if (manifest['model'], manifest['format']) != ('CMCC-SL1', 'cmcc-sl1-factory-v4'):
        raise ValueError('Expected a CMCC-SL1 v4 factory kit')
    for filename, expected in manifest['files'].items():
        if hashlib.sha256(kit.read(filename)).hexdigest() != expected:
            raise ValueError('Invalid factory file ' + filename)
    return manifest


def build(out, version, installer, keys):
    maker = installer / 'boards/cmcc-sl1/factory/package.py'
    name = 'CMCC-SL1-factory-install.zip'
    base = installer / 'out/cmcc-sl1/firmware' / name
    public = Ed25519PublicKey.from_public_bytes((keys / 'public').read_bytes())
    dest = out / 'first-install' / version
    dest.mkdir(parents=True, exist_ok=True)
    transition = out / 'transition' / version / 'cmcc-sl1-from-legacy.tar.gz'
    with tarfile.open(transition, 'r:gz') as update:
        if json.load(update.extractfile('manifest.json'))['version'] != version:
            raise ValueError('Unexpected transition version')
    with tempfile.TemporaryDirectory(dir=dest) as temp:
        work = Path(temp)
        for directory in ['factory', 'bootloader-ab', 'firmware']:
            (work / directory).mkdir()
        with zipfile.ZipFile(base) as kit:
            manifest = verified_data(kit, public)
            for file, directory in [('reader.bin', 'factory'), ('UBOOT-cold.gfh', 'bootloader-ab')]:
                (work / directory / file).write_bytes(kit.read(file))
            (work / 'bootloader-ab/SHA256SUMS').write_text(manifest['files']['UBOOT-cold.gfh']+'  UBOOT-cold.gfh\n')
        for file in ['BOOTIMG2.itb', 'ROOTFS2.ubi']:
            shutil.copyfile(out / 'firmware' / file, work / 'firmware' / file)
        shutil.copyfile(transition, work / 'firmware/CMCC-SL1-ab-update.tar.gz')
        # The v4 maker validates the signed transition and reconstructs the
        # static UBI volume to compare it with the new SquashFS before signing.
        subprocess.run([sys.executable, maker, work, keys], check=True)
        result = work / 'firmware' / name
        with zipfile.ZipFile(result) as kit:
            if verified_data(kit, public)['version'] != version:
                raise ValueError('Unexpected kit version')
            for file in ['BOOTIMG2.itb', 'ROOTFS2.ubi']:
                if kit.read(file) != (out / 'firmware' / file).read_bytes():
                    raise ValueError('Unexpected payload ' + file)
        (dest / 'firmware').mkdir(exist_ok=True)
        result.replace(dest / 'firmware' / name)
    subprocess.run([sys.executable, installer / 'tools/sl1-flash/portable/build.py', dest, keys], check=True)


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('out', type=Path)
    parser.add_argument('version')
    parser.add_argument('installer', type=Path)
    parser.add_argument('keys', type=Path)
    build(**vars(parser.parse_args()))
