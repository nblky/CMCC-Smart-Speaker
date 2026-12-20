#!/usr/bin/env python3
# SPDX-License-Identifier: GPL-2.0-only
"""Validate the S1 DTB, Android headers and payloads, and report flash budgets."""
import gzip
import hashlib
import json
from pathlib import Path
import re
import struct
import subprocess
import sys

from board_contract import verify_board

out = Path(sys.argv[1])
images = out / 'images'
kernel = (out / 'kernel/Image.gz').read_bytes()
dtb = (images / 'linux.dtb').read_bytes()
release = (out / 'kernel/kernel.release').read_text().strip()
ramfs = (out / 'rootfs/rootfs.cpio.xz').read_bytes()


def check(condition, label):
    if not condition:
        raise SystemExit(f'S1 image check failed: {label}')


check(re.fullmatch(r'7\.3\.\d+-cmcc-s1', release), 'board kernel')
raw_kernel = gzip.decompress(kernel)
# Pin the UART settings verified against the S1 factory system partition.
# The DTB verifies pin muxing separately. H5 gets its speed from this blob.
radio = (Path(__file__).resolve().parents[2] / 'linux/rtl8723ds-2m-rtscts.bin').read_bytes()
check(hashlib.sha256(radio).hexdigest() == '49cdddb793ad722ad13df1fd168137cf5b636c50933476bf28cf50b5a7fbb240'
      and raw_kernel.count(radio) == 1, 'S1 H5 2 Mbaud RTS/CTS config')
print('S1 RTL8723DS factory UART config embedded (2 Mbaud, RTS/CTS)')
check(dtb == (out / 'kernel/meson-axg-cmcc-s1.dtb').read_bytes(), 'DTB mismatch')
dual_radio = sys.argv[2:] == ['--dual-radio']
check(not sys.argv[2:] or dual_radio, 'unknown image check option')
print(f'{verify_board(images / "linux.dtb", dual_radio=dual_radio)} S1 DTB properties and provider references OK')
if dual_radio:
    subprocess.run(['shasum', '-a', '256', '-c', 'radio.sha256'], cwd=out / 'kernel', check=True)
dts = subprocess.check_output(['dtc', '-q', '-I', 'dtb', '-O', 'dts', images / 'linux.dtb'], text=True)
for item in ('cmcc,cmcc-s1', 'ntp,ntp8810-cmcc-s1', 'amlogic,axg-sound-card', 'dmic-codec',
             'PDM Capture', 'TDM_C Loopback', 'TDMIN_LB OUT', 'issi,is31fl3236a', 'adc-keys',
             'realtek,rtl8723ds-bt', 'cap-sdio-irq', 'dr_mode = "peripheral"', 'arm,scpi-sensors'):
    check(item in dts, item)
check(dts.count('compatible = "arm,cortex-a53"') == 4, 'four CPUs')
check(sorted(map(int, re.findall('ring:channel-([0-9]+)', dts))) == list(range(1, 37)), 'LED channels')
check({int(v,16) for v in re.findall(r'linux,code = <(0x[\da-f]+)>', dts)} == {114,115,164,169,248}, 'ADC buttons')
for name, offset, length in [('boot', 36, 15), ('system', 51, 98), ('data', 149, 107)]:
    node = re.search(r'partition@%x \{([^}]*)\}' % (offset << 20), dts)
    check(node and f'label = "{name}"' in node[1] and
          f'reg = <{offset << 20:#x} {length << 20:#x}>' in node[1], name)
for name, ramdisk, expected in [('boot.img', b'', b'root=ubi0:rootfs rootfstype=ubifs'),
                                ('boot-ram.img', ramfs, b'rdinit=/init rootfstype=ramfs')]:
    image = (images/name).read_bytes()
    magic, k, addr, r, _, d, _, _, page = struct.unpack_from('<8s8I', image)
    check(magic == b'ANDROID!' and addr == 0x02000000 and page == 2048 and expected in image[64:576], name)
    check((k,r,d) == (len(kernel),len(ramdisk),len(dtb)), f'{name} sizes')
    pos = page
    for blob in (kernel, ramdisk, dtb):
        check(image[pos:pos+len(blob)] == blob, f'{name} payload')
        pos += len(blob) + (-len(blob)) % page
    check(pos == len(image), f'{name} padding')
ubi = (images / 'system.ubi').read_bytes()
check(ubi == (out / 'rootfs/rootfs.ubi').read_bytes(), 'NAND payload')
# The fresh S1 ubinize image has two volume table blocks, then the rootfs
# volume. Agree on the complete UBIFS payload, not just /etc/cmcc-release.
peb, leb = 0x20000, 0x1f000
ubifs = out / 'rootfs/rootfs.ubifs'
blocks, remainder = divmod(ubifs.stat().st_size, leb)
check(not remainder and len(ubi) == (blocks + 2) * peb, 'S1 UBI geometry')
with ubifs.open('rb') as source:
    for number in range(blocks):
        base = (number + 2) * peb
        check(ubi[base:base+4] == b'UBI#' and struct.unpack_from('>II', ubi, base+16) == (2048, 4096),
              f'UBI header {number}')
        check(ubi[base+2048:base+2052] == b'UBI!' and struct.unpack_from('>II', ubi, base+2056) == (0, number),
              f'UBI volume or sequence {number}')
        check(ubi[base+4096:base+peb] == source.read(leb), f'UBIFS payload block {number}')
print(f'{blocks} UBIFS blocks match the system.ubi rootfs volume')
report = {'kernel':release, 'kernel_bytes':len(raw_kernel), 'kernel_gzip_bytes':len(kernel),
          'ubi_rootfs_blocks': blocks, 'files':{}}
for name, limit in [('boot.img',15<<20), ('boot-ram.img',48<<20), ('system.ubi',98<<20),
                    ('rootfs.ubifs',740*0x1f000)]:
    file = (out / 'rootfs' if name == 'rootfs.ubifs' else images) / name
    size = file.stat().st_size
    check(0 < size <= limit, name)
    report['files'][name] = {'bytes':size, 'limit_bytes':limit, 'headroom_bytes':limit-size,
                             'sha256':hashlib.sha256(file.read_bytes()).hexdigest()}
    print(f'{name}: {size} bytes ({size/(1<<20):.2f} MiB), {(limit-size)/(1<<20):.2f} MiB headroom')
(out/'report.json').write_text(json.dumps(report, indent=2)+'\n')
