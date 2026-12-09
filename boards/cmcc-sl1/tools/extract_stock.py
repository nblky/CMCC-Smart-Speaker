"""Recover this unit's full stock USRDATA and ROOTFS1 from its pinned raw NAND backup."""
import argparse
import hashlib
import json
import os
import struct
import sys
import tempfile
import zlib
from pathlib import Path

from inspect_userdata import check, inspect
from vendor.descramble import descramble_image

BASELINE = Path(__file__).resolve().parents[1] / "baseline" / "partitions.json"


def partitions(image, baseline):
    page = baseline["gpt_lba_size"]
    offset = baseline["gpt_header_offset"]
    check(image[offset:offset + 8] == b"EFI PART", "missing GPT")
    size, saved_crc = struct.unpack_from("<II", image, offset + 12)
    check(92 <= size <= page, "GPT header size")
    header = bytearray(image[offset:offset + size])
    header[16:20] = bytes(4)
    check(zlib.crc32(header) == saved_crc, "GPT header CRC mismatch")
    entries_lba, count, stride, crc = struct.unpack_from("<QIII", header, 72)
    start = offset - page + entries_lba * page
    table = image[start:start + count * stride]
    check(stride >= 128 and len(table) == count * stride and zlib.crc32(table) == crc,
          "GPT entry table mismatch")
    selected = {}
    expected = {p["name"]: p for p in baseline["partitions"]}
    for i in range(count):
        record = table[i * stride:(i + 1) * stride]
        if not any(record[:16]):
            continue
        name = record[56:128].decode("utf-16-le").rstrip("\0")
        if name not in ("USRDATA", "ROOTFS1"):
            continue
        first, last = struct.unpack_from("<QQ", record, 32)
        start, end = first * page, (last + 1) * page
        reference = expected[name]
        check(name not in selected and (start, end) == (reference["start"], reference["end_exclusive"]),
              f"{name} GPT range mismatch")
        part = image[start:end]
        check(hashlib.sha256(part).hexdigest() == reference["sha256"], f"{name} SHA-256 mismatch")
        selected[name] = part
    check(set(selected) == {"USRDATA", "ROOTFS1"}, "missing stock partition")
    inspect(selected["USRDATA"])
    return selected


def extract(raw, out):
    baseline = json.loads(BASELINE.read_text())
    with raw.open("rb") as source:
        check(hashlib.file_digest(source, "sha256").hexdigest() == baseline["raw_sha256"],
              "input does not match this unit's raw 2112-byte page backup")
    out.mkdir(mode=0o700, parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory(dir=out) as directory:
        tmp = Path(directory)
        logical = tmp / "logical.bin"
        _, _, sha = descramble_image(raw, logical, allow_partial=False)
        check(sha == baseline["logical_sha256"], "logical NAND SHA-256 mismatch")
        for name, data in partitions(logical.read_bytes(), baseline).items():
            dest = out / (name + "-stock.bin")
            if dest.exists():
                check(dest.read_bytes() == data, f"{dest} already exists with different data")
            else:
                stage = tmp / dest.name
                stage.write_bytes(data)
                stage.chmod(0o600)
                os.link(stage, dest)
            print(hashlib.sha256(data).hexdigest(), dest)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("raw", type=Path)
    parser.add_argument("output", type=Path)
    args = parser.parse_args()
    try:
        extract(args.raw, args.output)
    except (ValueError, OSError) as error:
        sys.exit(str(error))
