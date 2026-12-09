#!/usr/bin/env python3

import argparse
import hashlib
import io
import json
import os
from pathlib import Path
import tarfile
import tempfile


def main():
    parser = argparse.ArgumentParser(description="Pack a CMCC-S1 system.ubi for Web firmware verification")
    parser.add_argument("image", type=Path)
    parser.add_argument("output", type=Path)
    parser.add_argument("--kernel", required=True, help="Kernel release required by this root filesystem")
    parser.add_argument("--version", required=True, help="Firmware release shown in the Web UI")
    args = parser.parse_args()

    if not args.version.strip() or len(args.version.encode()) > 64 or not args.kernel.strip():
        parser.error("provide a kernel release and a firmware version of at most 64 bytes")
    if args.image.resolve() == args.output.resolve():
        parser.error("input and output must be different files")

    with args.image.open("rb") as image:
        size = os.fstat(image.fileno()).st_size
        if size <= 0 or size > 98 * 1024 * 1024 or size % (128 * 1024):
            parser.error("invalid CMCC-S1 system image size")
        header = image.read(64)
        if (header[:5] != b"UBI#\x01" or int.from_bytes(header[16:20], "big") != 2048
                or int.from_bytes(header[20:24], "big") != 4096):
            parser.error("invalid CMCC-S1 UBI header")
        image.seek(0)
        checksum = hashlib.sha256()
        for chunk in iter(lambda: image.read(1024 * 1024), b""):
            checksum.update(chunk)
        image.seek(0)
        manifest = json.dumps({
            "format": "cmcc-s1-sysupgrade-v1",
            "model": "CMCC-S1",
            "version": args.version,
            "kernel": args.kernel,
            "systemBytes": size,
            "systemSha256": checksum.hexdigest(),
        }, ensure_ascii=False).encode()

        with tempfile.TemporaryDirectory(dir=args.output.parent) as work:
            archive_path = Path(work) / args.output.name
            with tarfile.open(archive_path, "w", format=tarfile.USTAR_FORMAT) as archive:
                manifest_entry = tarfile.TarInfo("manifest.json")
                manifest_entry.size = len(manifest)
                archive.addfile(manifest_entry, io.BytesIO(manifest))
                image_entry = tarfile.TarInfo("system.ubi")
                image_entry.size = size
                archive.addfile(image_entry, image)
            archive_path.replace(args.output)


if __name__ == "__main__":
    main()
