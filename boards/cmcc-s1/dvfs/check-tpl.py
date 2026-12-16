#!/usr/bin/env python3
# SPDX-License-Identifier: GPL-2.0-only
"""离线比对 CMCC-S1 原机逻辑 TPL 分区备份，不访问 USB 或设备。"""
import argparse
import hashlib
from pathlib import Path

SLOT = 2 << 20
LENGTH = 0x9a400
STOCK = '843db51d12d64bdf9a60bd5fb8a00c6e03d9f295ee294f415e6d83576d657aa5'
EXTENDED = '35df8458f3ac17965598c5f5b40e83cfdb6310908fb5c28a2afb97e3df8d99d0'


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('backup', type=Path, help='本机完整的 8 MiB TPL 分区备份，不含 OOB')
    args = parser.parse_args()
    if args.backup.stat().st_size != SLOT*4:
        parser.error('需要本机 8 MiB 逻辑 TPL 分区')
    data = args.backup.read_bytes()
    count = 0
    for index in range(4):
        slot = data[index*SLOT:(index+1)*SLOT]
        if slot == b'\xff'*SLOT:
            continue
        digest = hashlib.sha256(slot[:LENGTH]).hexdigest()
        print(f'TPL {index}  {digest}')
        if digest not in (STOCK, EXTENDED):
            parser.error('此引导版本未适配，停止使用本批 1488 首刷及 TPL 回退镜像。')
        count += 1
    if not count:
        parser.error('备份内无可识别的 TPL')
    print('已使用的 TPL 槽均与本批支持的引导版本匹配。还需核对 CMCC-S1 板型、BL2 和分区布局。')


if __name__ == '__main__':
    main()
