#!/usr/bin/env python3
# SPDX-License-Identifier: GPL-2.0-only
"""Boot the S1 audio contract test under QEMU without a disk or a network."""
import argparse
import gzip
from pathlib import Path
import stat
import subprocess


def initramfs(out):
    archive = bytearray()

    # Write newc directly so /dev/console and /dev/null need no host privileges.
    def add(name, mode, data=b'', device=(0, 0)):
        name = name.encode() + b'\0'
        fields = (len(archive) + 1, mode, 0, 0, 1, 0, len(data), 0, 0, *device, len(name), 0)
        archive.extend(b'070701' + ''.join(f'{v:08x}' for v in fields).encode() + name)
        archive.extend(bytes(-len(archive) % 4))
        archive.extend(data)
        archive.extend(bytes(-len(archive) % 4))

    for directory in ('bin', 'dev', 'proc', 'run', 'etc', 'tmp', 'sys'):
        add(directory, stat.S_IFDIR | 0o755)
    add('dev/console', stat.S_IFCHR | 0o600, device=(5, 1))
    add('dev/null', stat.S_IFCHR | 0o666, device=(1, 3))
    add('etc/group', stat.S_IFREG | 0o644, b'root:x:0:\naudio:x:29:\n')
    for path in (out / 'qemu/init', out / 'qemu/cmcc-web', out / 'cmcc-sserverd', out / 'cmcc-sserverd-mcp'):
        add(path.name, stat.S_IFREG | 0o755, path.read_bytes())
    add('TRAILER!!!', 0)
    image = out / 'qemu/init.cpio.gz'
    image.write_bytes(gzip.compress(archive, compresslevel=1, mtime=0))
    return image


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('kernel', type=Path)
    parser.add_argument('out', type=Path)
    args = parser.parse_args()
    if not args.kernel.is_file():
        parser.error('set QEMU_KERNEL to a bootable ARM64 virt Image')
    command = [
        'qemu-system-aarch64', '-M', 'virt', '-cpu', 'cortex-a53', '-m', '256M',
        '-nographic', '-no-reboot', '-nic', 'none', '-monitor', 'none',
        '-kernel', args.kernel, '-initrd', initramfs(args.out),
        '-append', 'console=ttyAMA0 rdinit=/init panic=-1 quiet',
    ]
    log = args.out / 'qemu/output.log'
    with log.open('wb') as stream:
        result = subprocess.run(command, timeout=60, stdin=subprocess.DEVNULL,
                                stdout=stream, stderr=subprocess.STDOUT)
    lines = log.read_text(errors='replace').splitlines()
    if result.returncode or 'CMCC_S1_ARM64_RUST_OK' not in lines:
        print('\n'.join(lines[-30:]))
        raise SystemExit(f'S1 test failed, see {log}')
    for line in lines:
        if line.startswith(('S1-RUST ', 'GET ', 'PUT ', 'CMCC_S1_ARM64_RUST_OK')):
            print(line)


if __name__ == '__main__':
    main()
