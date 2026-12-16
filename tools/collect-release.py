#!/usr/bin/env python3
# SPDX-License-Identifier: GPL-2.0-only
"""Assemble a versioned developer kit using only allowlisted files."""
import argparse
import hashlib
import json
from pathlib import Path
import shutil
import tarfile
import tempfile
import zipfile

ROOT = Path(__file__).resolve().parent.parent


def digest(path):
    with path.open('rb') as file:
        return hashlib.file_digest(file, 'sha256').hexdigest()


def require(ok, what):
    if not ok:
        raise ValueError(f'Failed release check: {what}')


def checksum(src):
    expected = f'{digest(src)}  {src.name}'
    require(expected in (src.parent / 'SHA256SUMS').read_text().splitlines(), src)


def collect(stage, version, burn):
    out = ROOT / 'out'
    def put(src, folder, name=None, *, checked=True):
        if checked:
            checksum(src)
        target = stage / folder / (name or src.name)
        target.parent.mkdir(exist_ok=True, parents=True)
        shutil.copy2(src, target)
        require(digest(target) == digest(src), target)
        return target

    for board, model, package in [('cmcc-s1','CMCC-S1','CMCC-S1-web-upgrade.tar.gz'),
                                   ('cmcc-sl1','CMCC-SL1','CMCC-SL1-ab-update.tar.gz'),
                                   ('cmcc-mini-s1i','CMCC-MINI S1I','CMCC-MINI-S1I-web-upgrade.tar.gz')]:
        src = out / board
        first = src / 'first-install' / version
        web = put(src / 'release' / version / package, 'web-upgrade')
        with tarfile.open(web, 'r:gz') as archive:
            meta = json.load(archive.extractfile('manifest.json'))
            require((meta['model'], meta['version']) == (model,version), web)
        if board == 'cmcc-mini-s1i':
            for platform, suffix in [('installer',''), ('installer-windows','-Windows')]:
                name = f'CMCC-MINI-S1I-First-Install{suffix}.zip'
                kit = put(src / platform / name, f'first-install/{board}', checked=False)
                with zipfile.ZipFile(kit) as z:
                    prefix = kit.stem + '/'
                    require(z.testzip() is None and z.read(prefix+'VERSION').decode().strip() == version, kit)
                    require(z.read(prefix+'firmware.tar.gz') == web.read_bytes(), kit)
                    require(z.read(prefix+'minis1-installer.bin') == (src/'installer/minis1-installer.bin').read_bytes(), kit)
                    for item in z.read(prefix+'SHA256SUMS').decode().splitlines():
                        expected, member = item.split()
                        require(hashlib.sha256(z.read(prefix+member)).hexdigest() == expected, member)
            continue
        transition = src / 'transition' / version
        old = put(transition / f'{board}-from-legacy.tar.gz', f'transition/{board}')
        with tarfile.open(old, 'r:gz') as archive:
            signed = json.load(archive.extractfile('manifest.json'))
            require(all(signed[k] == meta[k] for k in ('model','version','system','boot','kernel')), old)
        if board == 'cmcc-s1':
            put(transition / 'usb/CMCC-S1-recovery-only.img', f'transition/{board}')
            put(first / 'CMCC-S1-First-Install-1488.img', f'first-install/{board}')
            put(first / 'CMCC-S1-TPL-1200-rollback.img', 'rollback')
        else:
            kit = put(first / 'firmware/CMCC-SL1-factory-install.zip', f'first-install/{board}', checked=False)
            with zipfile.ZipFile(kit) as z:
                require(z.testzip() is None and json.loads(z.read('manifest.json'))['version'] == version, kit)
                for name in ('ROOTFS2.ubi', 'BOOTIMG2.itb'):
                    require(z.read(name) == (src/'firmware'/name).read_bytes(), name)
            for system in ('darwin','linux','windows'):
                for arch in ('amd64','arm64'):
                    name = f'sl1-flash-{system}-{arch}' + ('.exe' if system == 'windows' else '')
                    put(first / 'terminal' / name, f'first-install/{board}/terminal')
    put(ROOT/'boards/cmcc-s1/dvfs/check-tpl.py', 'tools', checked=False)
    put(ROOT/'tools/cmcc-update.py', 'tools', checked=False)
    with zipfile.ZipFile(burn) as z:
        require(z.testzip() is None and any('Setup_Aml_Burn_Tool' in name for name in z.namelist()), burn)
    put(burn, 'tools', 'Aml_Burn_Tool.zip', checked=False)
    (stage / 'README.md').write_text((ROOT/'docs/release-kit.md').read_text().replace('@VERSION@',version))
    files = sorted(f for f in stage.rglob('*') if f.is_file())
    (stage/'SHA256SUMS').write_text(''.join(f'{digest(f)}  {f.relative_to(stage)}\n' for f in files))


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--burn-tool', required=True, type=Path)
    args = parser.parse_args()
    version = (ROOT/'VERSION').read_text().strip()
    target = ROOT/'out/delivery'/version
    if target.exists():
        parser.error(f'{target} already exists')
    target.parent.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory(dir=target.parent) as temp:
        stage = Path(temp)/version
        collect(stage, version, args.burn_tool)
        stage.rename(target)
    print(target)


if __name__ == '__main__':
    main()
