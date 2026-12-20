#!/usr/bin/env python3
# SPDX-License-Identifier: GPL-2.0-only
"""Offline S1 regression. Use a networkless ARM64 Docker container, never a device.

Mount the two unpacked packages (boot.img and fs/) at /v1 and /r2, the
hotfix at /repair.sh and saved legacy partitions at /legacy-{recovery,misc}.
Only ordinary files inside a fresh chroot are used as flash devices.
"""
import os
from pathlib import Path
import subprocess


if not Path('/.dockerenv').is_file() or not __debug__:
    raise SystemExit('Run with assertions enabled in an offline ARM64 Docker container')

root = Path('/tmp/s1-test')
root.mkdir()
checker = 'usr/sbin/cmcc-s1-migrate'
payload = 'usr/share/cmcc-s1/migration/recovery.img'
backup_dir = root / 'run/cmcc-s1-data/cmcc-recovery-backup'
block = 128 << 10
boot = Path('/v1/boot.img').read_bytes()
image = (Path('/v1/fs') / payload).read_bytes()
legacy = Path('/legacy-recovery').read_bytes()
misc = Path('/legacy-misc').read_bytes()
goal = image.ljust(16 << 20, b'\xff')
assert Path('/r2/boot.img').read_bytes() == boot
assert (Path('/r2/fs') / payload).read_bytes() == image


def put(name, data, mode=0o600):
    path = root / name
    path.parent.mkdir(parents=True, exist_ok=True)
    assert not path.is_symlink()
    path.write_bytes(data if isinstance(data, bytes) else data.encode())
    path.chmod(mode)


def run(cmd, expected, error=False):
    proc = subprocess.run(cmd, capture_output=True, text=True, timeout=30)
    output = (proc.stdout + proc.stderr).strip()
    print(' '.join(cmd[-2:]), proc.returncode, output)
    assert bool(proc.returncode) == error and expected in output
    assert (root / 'dev/mtd1').read_bytes() == misc
    assert (root / 'dev/mtd2').read_bytes() == physical


def tool(args, expected, error=False):
    run(['chroot', str(root), '/' + checker, *args.split()], expected, error)


def repair(action, expected, error=False):
    run(['sh', '/repair.sh', action], expected, error)
    assert not list((root / 'tmp').glob('cmcc-s1-bootfix.*'))
    assert not (root / 'actions').exists() and not backup_dir.exists()
    assert (root / 'dev/mtd0').read_bytes() == legacy


def boot_partition(index, data=boot):
    # A bad block has no logical image bytes, even in the middle of boot.img.
    put('sys/class/mtd/mtd2/bad_blocks', str(int(index >= 0)))
    put('bad', str(index))
    off = index * block
    raw = data.ljust(15 << 20, b'\xff')
    if index >= 0:
        raw = raw[:off] + b'\xcc'*block + raw[off:-block]
    put('dev/mtd2', raw)
    return raw


# Run the actual embedded BusyBox, libc, and ARM64 migration binaries.
for name in ['bin/busybox', 'lib/ld-linux-aarch64.so.1', 'lib/libc.so.6', 'lib/libresolv.so.2',
             'lib/libm.so.6', 'etc/ld.so.cache', checker, payload, 'etc/cmcc-release']:
    put(name, (Path('/v1/fs') / name).read_bytes(), 0o755)
(root / 'lib64').symlink_to('lib')
for name in 'sh mktemp sha256sum awk cat gzip base64 chmod rm grep df wc ln cp sync mv flock head dd'.split():
    (root / 'bin' / name).symlink_to('busybox')
(root / 'tmp').mkdir()
(root / 'run/cmcc-s1-data').mkdir(parents=True)
put('proc/device-tree/model', b'China Mobile CMCC-S1\0')
put('proc/cmdline', boot[64:576].rstrip(b'\0'))
mounts = ('ubi0:rootfs / ubifs rw,relatime,ubi=0,vol=0 0 0\n'
          'ubi1:data /run/cmcc-s1-data ubifs rw,noexec,ubi=1,vol=0 0 0\n')
put('proc/mounts', mounts)
put('etc/mtab', mounts)
put('run/cmcc-settings-ready', '')
put('dev/null', '')
for idx, (name, off, size, bad) in enumerate([('recovery', 20, 16, 0), ('misc', 16, 2, 0),
                                             ('boot', 36, 15, 1), ('system', 51, 98, 7), ('data', 149, 107, 3)]):
    props = dict(name=name, offset=off << 20, size=size << 20, type='nand', erasesize=block,
                 writesize=2048, flags='0x400', bad_blocks=bad)
    for key, value in props.items():
        put(f'sys/class/mtd/mtd{idx}/{key}', str(value)+'\n')
put('dev/mtd0', legacy)
put('dev/mtd1', misc)
physical = boot_partition(378 - 288)
put('blank', b'\xff'*(16 << 20))
put('usr/sbin/nanddump', '''#!/bin/sh
set -eu
[ "$1" = -q ] && [ "$2" = --bb=skipbad ] && [ "$3" = -l ] || exit 1
if [ -f /ecc ]; then cat /ecc >&2; fi
if [ "$5" = /dev/mtd2 ] && [ "$(cat /bad)" -ge 0 ]; then
    bad=$(cat /bad)
    { dd if="$5" bs=131072 count="$bad" 2>/dev/null
      dd if="$5" bs=131072 skip=$((bad + 1)) 2>/dev/null; } | head -c "$4"
else
    head -c "$4" "$5"
fi
''', 0o755)
put('usr/sbin/flash_erase', '''#!/bin/sh
set -eu
[ "$*" = "-q /dev/mtd0 0 0" ] || exit 1
echo erase >> /actions
cat /blank > /dev/mtd0
''', 0o755)
put('usr/sbin/nandwrite', f'''#!/bin/sh
set -eu
[ "$*" = "-q --input-size={len(image)} /dev/mtd0 -" ] || exit 1
echo write >> /actions
if [ -f /interrupt ]; then dd of=/dev/mtd0 bs=2048 count=3 conv=notrunc 2>/dev/null; exit 1; fi
dd of=/dev/mtd0 bs=2048 conv=notrunc 2>/dev/null
''', 0o755)
# Run the host script unmodified, substituting a local shell for the SSH link.
put('host/ssh', '''#!/bin/sh
set -eu
[ "$1 $2" = "-T root@192.168.78.1" ] || exit 1
exec chroot /tmp/s1-test /bin/sh -c "$3"
''', 0o755)
os.environ['PATH'] = str(root/'host') + ':' + os.environ['PATH']
original = (root / checker).read_bytes()
tool('status', 'unexpected boot NAND offset, type or bad blocks', True)
repair('check', 'pending')
put('proc/device-tree/model', b'China Mobile CMCC-SL1\0')
repair('apply', 'requires the CMCC-S1 NAND migration system', True)
put('proc/device-tree/model', b'China Mobile CMCC-S1\0')
physical = boot_partition(90, b'wrong' + boot[5:])
repair('apply', 'boot.img SHA-256 mismatch', True)
physical = boot_partition(90)
put(payload, image[:-1])
repair('apply', 'Recovery image mismatch', True)
put(payload, image)
put('proc/mounts', mounts.replace(' / ubifs rw,', ' / ubifs ro,'))
repair('apply', 'System volume is read-only', True)
put('proc/mounts', mounts)
assert (root / checker).read_bytes() == original
repair('apply', 'Migration tool repaired')
assert (root / (checker + '.pre-bootfix')).read_bytes() == original
assert (root / checker).read_bytes() == (Path('/r2/fs') / checker).read_bytes()
repair('apply', 'Already repaired')
tool('status', 'pending')
tool('check', 'pending')
# The corrected tool is identical to the one in the new package.
put('etc/cmcc-release', Path('/r2/fs/etc/cmcc-release').read_bytes())
repair('apply', 'Wrong migration version', True)
install = 'install --confirm'
for field, wrong, reason in [('mtd0/bad_blocks', '1', 'recovery NAND bad_blocks=1'),
                             ('mtd1/bad_blocks', '1', 'misc NAND bad_blocks=1'),
                             ('mtd2/bad_blocks', '86', '4456448 usable bytes'),
                             ('mtd2/bad_blocks', 'abc', 'invalid bad_blocks'),
                             ('mtd2/type', 'nor', 'MTD type='),
                             ('mtd2/offset', '0', 'NAND offset='),
                             ('mtd2/writesize', '4096', 'NAND geometry')]:
    path = root / 'sys/class/mtd' / field
    saved = path.read_bytes()
    path.write_text(wrong)
    tool(install, reason, True)
    path.write_bytes(saved)
physical = boot_partition(-1)
tool('check', 'pending')
physical = boot_partition(1)
tool('check', 'pending')
physical = boot_partition(1, boot[:-1] + bytes([boot[-1] ^ 1]))
tool(install, 'boot.img SHA-256 mismatch', True)
physical = boot_partition(-1)[:len(boot) - 2048]
put('dev/mtd2', physical)
tool(install, 'expected 4556800', True)
physical = boot_partition(90)
put('ecc', 'ECC: 1 uncorrectable bitflip(s) at offset 0x00000800\n')
tool(install, 'uncorrectable', True)
put('ecc', 'ECC: 1 corrected bitflip(s) at offset 0x00000800\n')
tool('check', 'pending')
(root / 'ecc').unlink()
put('run/cmcc-s1-data/cmcc-s1-update/pending', '1')
tool(install, 'pending firmware', True)
(root / 'run/cmcc-s1-data/cmcc-s1-update/pending').unlink()
assert not (root / 'actions').exists() and not backup_dir.exists()

# Lose power during the simulated write, then recover using the first backup.
put('interrupt', '1')
tool(install, 'nandwrite', True)
(root / 'interrupt').unlink()
backup, = backup_dir.glob('legacy-*.bin')
assert backup.read_bytes() == legacy and (backup_dir / 'pending').exists()
partial = (root / 'dev/mtd0').read_bytes()
assert partial[:2048] == goal[:2048] and partial != goal
put('dev/mtd0', b'wrong' + partial[5:])
tool(install, 'unexpected Recovery contents', True)
put('dev/mtd0', partial)
tool('check', 'pending')
tool(install, 'reboot')
assert (root / 'dev/mtd0').read_bytes() == goal and not (backup_dir / 'pending').exists()
tool(install, 'reboot')
put('sys/class/mtd/mtd0/flags', '0x0')
tool('status', 'ready')
tool('check', 'ready')
tool(install, 'ready')
assert (root / 'actions').read_text() == 'erase\nwrite\nerase\nwrite\n'
assert backup.read_bytes() == legacy
print('S1 bootfix and r2 simulation passed')
