"""Check the two UBI volume tables and block headers against CMCC_SL1 geometry."""
import argparse
import json
import struct
import sys
import zlib
from pathlib import Path

PAGE = 2048
PEB = 131072
DATA = 4096
LEB = PEB - DATA
LAYOUT = 0x7FFFEFFF
VOLUME_BLOCKS = 129
PARTITION_BLOCKS = 153


def check(ok, detail):
    if not ok:
        raise ValueError(detail)


def check_crc(record, label):
    actual = zlib.crc32(record[:-4]) ^ 0xffffffff
    expected, = struct.unpack_from(">I", record, len(record) - 4)
    check(actual == expected, f"{label} CRC mismatch")


def inspect(image):
    blocks, remainder = divmod(len(image), PEB)
    check(not remainder and 2 < blocks <= PARTITION_BLOCKS, "unexpected image size")
    tables = {}
    logical = set()
    free = 0
    for index in range(blocks):
        block = image[index * PEB:(index + 1) * PEB]
        ec = block[:64]
        check(ec[:5] == b"UBI#\x01", f"PEB {index}: missing EC header")
        check_crc(ec, f"PEB {index} EC")
        check(struct.unpack_from(">II", ec, 16) == (PAGE, DATA), "incorrect UBI offsets")
        vid = block[PAGE:PAGE + 64]
        if vid == b"\xff" * 64:
            free += 1
            continue
        check(vid[:5] == b"UBI!\x01", f"PEB {index}: invalid VID header")
        check_crc(vid, f"PEB {index} VID")
        volume, lnum = struct.unpack_from(">II", vid, 8)
        if volume == LAYOUT:
            check(lnum in (0, 1) and lnum not in tables, "unexpected layout LEB")
            tables[lnum] = block[DATA:DATA + 128 * 172]
        else:
            check(volume == 0 and lnum < VOLUME_BLOCKS and lnum not in logical,
                  f"unexpected user volume or LEB in PEB {index}")
            logical.add(lnum)
            if lnum == 0:
                check(block[DATA:DATA+4] == b"\x31\x18\x10\x06", "missing UBIFS superblock")
    check(0 in logical, "missing useradata LEB 0")
    check(set(tables) == {0, 1} and tables[0] == tables[1], "volume table copies mismatch")
    table = tables[0]
    for slot in range(128):
        record = table[slot * 172:(slot + 1) * 172]
        check_crc(record, f"volume table slot {slot}")
        if slot:
            check(record[:4] == b"\0" * 4, f"unexpected second volume at slot {slot}")
    reserved, alignment, padding, kind, updating, name_len = struct.unpack_from(">IIIBBH", table)
    name = table[16:16 + name_len]
    check((reserved, alignment, padding, kind, updating, name, table[144]) ==
          (VOLUME_BLOCKS, 1, 0, 1, 0, b"useradata", 0), "volume record differs from factory")
    return dict(volume_id=0, name=name.decode(), type="dynamic", flags=table[144],
                page=PAGE, peb=PEB, leb=LEB, reserved_lebs=reserved, image_pebs=blocks,
                layout_pebs=len(tables), volume_pebs=len(logical), ec_only_pebs=free)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("image", type=Path)
    args = parser.parse_args()
    try:
        print(json.dumps(inspect(args.image.read_bytes()), indent=2))
    except (OSError, ValueError) as error:
        sys.exit(str(error))
