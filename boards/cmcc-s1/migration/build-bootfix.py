#!/usr/bin/env python3
# SPDX-License-Identifier: GPL-2.0-only
"""Build the SSH repair for the shipped S1 migration image without signing keys."""
import base64
import gzip
from pathlib import Path
import sys
import tarfile
import tempfile

from build import build_migrator, need, sha


# Pin the shipped archive. Rebuilding today's kernel or using a different
# device's public key would produce a tool that cannot check the deployed boot.
def build(output):
    root = output.resolve() / 'transition/2026.12.2-dev'
    stem = 'CMCC-S1-2026.12.2-dev-migration'
    archive = root / 'migration' / (stem + '.tar.gz')
    need(sha(archive.read_bytes()) == 'c715a07731d504b96f3c95955c7bcaaff4edd592c83d6b96ed06a999da718fc8',
         'expected the original CMCC-S1 2026.12.2-dev-migration package')
    with tarfile.open(archive, 'r:gz') as package:
        boot = package.extractfile('boot.img').read()
    args = boot[64:576].rstrip(b'\0').decode().split()
    option, = [arg for arg in args if arg.startswith('cmcc_s1_migrate=')]
    target, _, legacy = option.split('=', 1)[1].split(':')
    dest = root / 'migration-bootfix'
    dest.mkdir(exist_ok=True)
    with tempfile.TemporaryDirectory(dir=dest) as tmp:
        tool = Path(tmp) / 'cmcc-s1-migrate'
        build_migrator(tool, boot, target, legacy)
        binary = tool.read_bytes()
        data = base64.encodebytes(gzip.compress(binary, mtime=0)).decode().strip()
        template = Path(__file__).with_name('bootfix.sh.in').read_text()
        script = Path(tmp) / (stem + '-bootfix.sh')
        script.write_text(template.replace('@TOOL_SHA256@', sha(binary)).replace('@TOOL_DATA@', data))
        sums = Path(tmp) / 'SHA256SUMS'
        sums.write_text(f'{sha(script.read_bytes())}  {script.name}\n')
        guide = Path(__file__).resolve().parents[3] / 'docs/s1-migration.md'
        (dest / 'README.md').write_bytes(guide.read_bytes())
        script.replace(dest / script.name)
        sums.replace(dest / sums.name)
    print(dest / script.name)


if __name__ == '__main__':
    build(Path(sys.argv[1]))
