"""Convert AArch64 BL immediates between relative and image offsets."""

import struct


def arm64_branch_filter(image: bytes, *, encode: bool) -> bytes:
    data = bytearray(image)
    mask = 0x03FFFFFF
    opcode = 0x94000000
    for offset in range(0, len(data) - 3, 4):
        (word,) = struct.unpack_from("<I", data, offset)
        if word & ~mask == opcode:
            position = offset // 4
            immediate = word + position if encode else word - position
            struct.pack_into("<I", data, offset, opcode | (immediate & mask))
    return bytes(data)
