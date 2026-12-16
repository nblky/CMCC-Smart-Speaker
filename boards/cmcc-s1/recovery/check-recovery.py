#!/usr/bin/env python3
"""Check a complete S1 Recovery image before wrapping it for USB migration."""
import hashlib
from pathlib import Path
import struct
import sys


def check(image, label):
    if not 2048 < len(image) < 16 << 20 or image[:8] != b"ANDROID!":
        raise ValueError("invalid Recovery image")
    kernel, _, ramdisk, _, dtb, _, _, page = struct.unpack_from("<8I", image, 8)
    args = image[64:576].rstrip(b"\0").split()
    if (page != 2048 or not all((kernel, ramdisk, dtb)) or not label
            or image[48:64].rstrip(b"\0") != label.encode("ascii")
            or b"cmcc_s1_recovery=1" not in args or b"cmcc_s1_recovery_test=1" in args):
        raise ValueError("not a NAND Recovery for the expected S1 protocol")
    offset = page
    digest = hashlib.sha1()  # Android boot v0 image ID
    for size in (kernel, ramdisk, dtb):
        digest.update(image[offset:offset + size])
        digest.update(struct.pack("<I", size))
        offset += size + (-size % page)
    if offset != len(image) or digest.digest() != image[576:596]:
        raise ValueError("damaged Recovery payload")


if __name__ == "__main__":
    check(Path(sys.argv[1]).read_bytes(), sys.argv[2])
