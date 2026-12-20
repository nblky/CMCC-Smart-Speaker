#!/usr/bin/env python3
# SPDX-License-Identifier: GPL-2.0-only
"""Make a signed v2 migration build, using an independently verified S1 release."""
import argparse
import gzip
import hashlib
import json
import os
from pathlib import Path
import runpy
import struct
import subprocess
import tarfile
import tempfile


board = Path(__file__).resolve().parents[1]
web = board.parents[1] / 'app/webui'
android = runpy.run_path(str(board / 'post-image.py'))
check_recovery = runpy.run_path(str(board / 'recovery/check-recovery.py'))['check']


def sha(data):
    return hashlib.sha256(data).hexdigest()


def need(ok, reason):
    if not ok:
        raise ValueError(reason)


def build_migrator(destination, boot, target, legacy):
    # Match the logical image length and SHA-256 verified by the v2 installer.
    flags = (f'-s -w -X main.bootBytes={len(boot)} -X main.bootSHA={sha(boot)} '
             f'-X main.targetSHA={target} -X main.legacyLabel={legacy}')
    subprocess.run(['go', 'build', '-trimpath', '-ldflags', flags, '-o', destination,
                    './cmd/cmcc-s1-migrate'], cwd=web, check=True,
                   env=dict(os.environ, GOOS='linux', GOARCH='arm64', CGO_ENABLED='0'))


def build(args, stage):
    output = args.output.resolve()
    base = output / 'recovery-upgrade'
    version = args.version + '-migration-r2'
    need(len(version) <= 64, 'version too long')
    package = output / 'release' / args.version / 'CMCC-S1-web-upgrade.tar.gz'
    kernel = output / 'migration/kernel'
    release = (kernel / 'kernel.release').read_text().strip()
    def run(*cmd, **kw):
        subprocess.run(cmd, check=True, cwd=web, **kw)
    helper = stage / 'cmcc-upgrade'
    run('go', 'build', '-o', helper, './cmd/cmcc-upgrade')
    run(helper, 'verify', package)
    with tarfile.open(package, 'r:gz') as f:
        meta = json.load(f.extractfile('manifest.json'))
    need(meta['version'] == args.version and meta['kernel'] == release and
         meta['boot']['sha256'] == sha((base / 'boot.img').read_bytes()), 'mismatched base build')
    image = (base / 'recovery.img').read_bytes()
    check_recovery(image, 'CMCC-S1-REC-v3')
    ks, _, rs, _, ds = struct.unpack_from('<5I', image, 8)
    dtb = (base / 'linux.dtb').read_bytes()
    start = 2048 + ((ks+2047)//2048 + (rs+2047)//2048)*2048
    need(image[start:start+ds] == dtb and image[2048:2048+ks] == (output / 'kernel/Image.gz').read_bytes(),
         'Recovery is not from the matching S1 kernel build')
    need((base / 'boot.img').read_bytes()[2048:2048+ks] == image[2048:2048+ks], 'wrong boot kernel')
    need((kernel / 'meson-axg-cmcc-s1.dtb').read_bytes() == (output / 'kernel/meson-axg-cmcc-s1.dtb').read_bytes(),
         'base device tree changed, rebuild release')
    special = (kernel / 'Image.gz').read_bytes()
    need(b'cmcc_s1_migrate=' in gzip.decompress(special) and
         b'cmcc_s1_migrate=' not in gzip.decompress(image[2048:2048+ks]), 'kernel isolation failed')
    public = (args.key / 'public').read_bytes()
    need(len(public) == 32, 'invalid legacy public key')
    legacy = 'S1R-' + sha(public)[:12]
    target = sha(image.ljust(16 << 20, b'\xff'))
    cmdline = android['NAND_CMDLINE'] + f' cmcc_s1_migrate={target}:{image[576:596].hex()}:{legacy}'
    need(len(cmdline) < 512, 'Android kernel command line truncated')
    boot = stage / 'boot.img'
    android['android_boot_image'](boot, special, b'', dtb, cmdline, kernel_address=0x02000000, name=b'CMCC-S1-MIG')
    (stage / 'recovery.img').write_bytes(image)
    env = dict(os.environ, GOOS='linux', GOARCH='arm64', CGO_ENABLED='0')
    run('go', 'build', '-trimpath', '-ldflags=-s -w', '-o', stage / 'cmcc-web', '.', env=env)
    build_migrator(stage / 'cmcc-s1-migrate', boot.read_bytes(), target, legacy)
    run('docker', 'run', '--rm', '--network', 'none', '--platform', 'linux/arm64',
        '-v', args.volume + ':/build:ro', '-v', f'{stage}:/stage',
        '-v', f'{board}/migration/rootfs.sh:/rootfs.sh:ro', '-e', 'PROFILE',
        '-e', 'BASE_VERSION='+args.version, '-e', 'MIGRATION_VERSION='+version,
        '-e', 'BASE_SHA256='+meta['system']['sha256'], args.builder,
        '/build/cmcc-s1/host/bin/fakeroot', '--', '/bin/sh', '/rootfs.sh')
    temp = stage / 'unsigned-internal.tar.gz'
    run(helper, 'pack', version, release, stage / 'system.ubifs', boot, temp)
    filename = 'CMCC-S1-' + version + '.tar.gz'
    result = stage / filename
    run('go', 'run', './cmd/cmcc-transition', 'cmcc-s1', version, args.key.resolve(), temp, result)
    # The v2 uploader also needs 4 MiB free on data beyond the uploaded size.
    print('Legacy upload, minimum free data:', result.stat().st_size + (4 << 20), 'bytes')
    dest = output / 'transition' / args.version / 'migration-r2'
    dest.mkdir(parents=True, exist_ok=True)
    (stage / 'SHA256SUMS').write_text(sha(result.read_bytes())+'  '+filename+'\n')
    (stage / 'README.md').write_bytes((board.parents[1] / 'docs/s1-migration.md').read_bytes())
    for name in (filename, 'SHA256SUMS', 'README.md'):
        (stage / name).replace(dest / name)
    print(dest / filename)


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('output', type=Path)
    parser.add_argument('version')
    parser.add_argument('key', type=Path)
    parser.add_argument('volume')
    parser.add_argument('builder')
    options = parser.parse_args()
    with tempfile.TemporaryDirectory(dir=options.output / 'migration') as tmp:
        build(options, Path(tmp).resolve())
