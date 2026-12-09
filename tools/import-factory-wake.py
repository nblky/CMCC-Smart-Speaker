#!/usr/bin/env python3
"""Import factory wake assets from an unpacked CMCC-S1 root filesystem."""

import argparse
import hashlib
from pathlib import Path
import shutil
from tempfile import TemporaryDirectory

PROJECT = Path(__file__).resolve().parent.parent
MANIFEST = PROJECT / "package/cmcc-factory-wake/assets.sha256"
ASSETS = PROJECT / ".cache/cmcc-factory-wake"


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("rootfs", type=Path, help="unpacked CMCC-S1 stock rootfs")
    args = parser.parse_args()
    ASSETS.parent.mkdir(parents=True, exist_ok=True)
    with TemporaryDirectory(dir=ASSETS.parent) as temporary:
        staged = Path(temporary)
        for entry in MANIFEST.read_text().splitlines():
            checksum, target = entry.split(maxsplit=1)
            name = Path(target).name
            parent = "usr/lib" if target.startswith("lib/") else "etc/sai_swos/sai_config"
            source = args.rootfs / parent / name
            try:
                data = source.read_bytes()
            except OSError as error:
                parser.error(str(error))
            if hashlib.sha256(data).hexdigest() != checksum:
                parser.error(f"SHA-256 mismatch: {source}")
            output = staged / target
            output.parent.mkdir(exist_ok=True)
            output.write_bytes(data)
        shutil.copytree(staged, ASSETS, dirs_exist_ok=True)
    print(f"Imported factory wake assets into {ASSETS}")


if __name__ == "__main__":
    main()
