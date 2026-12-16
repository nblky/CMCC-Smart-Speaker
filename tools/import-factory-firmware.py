#!/usr/bin/env python3
"""Import only known factory firmware partitions, never a whole device dump."""

import argparse
import hashlib
from pathlib import Path
import shutil
import tempfile


ROOT = Path(__file__).resolve().parents[1] / 'factory-firmware'


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('board', choices=sorted(p.parent.name for p in ROOT.glob('*/SHA256SUMS')))
    parser.add_argument('source', type=Path)
    args = parser.parse_args()
    board = ROOT / args.board
    target = board / 'images'
    if target.exists():
        parser.error(f'{target} already exists, refusing to overwrite')
    with tempfile.TemporaryDirectory(dir=board) as tmp:
        for line in (board / 'SHA256SUMS').read_text().splitlines():
            digest, name = line.split('  ')
            if not name or Path(name).name != name or name in ('.', '..'):
                parser.error('invalid partition name')
            dest = Path(tmp) / name
            shutil.copyfile(args.source / name, dest)
            with dest.open('rb') as f:
                if hashlib.file_digest(f, 'sha256').hexdigest() != digest:
                    parser.error(f'{name}: wrong factory image or revision')
            print(f'{args.board}/{name}: OK')
        Path(tmp).rename(target)


if __name__ == '__main__':
    main()
