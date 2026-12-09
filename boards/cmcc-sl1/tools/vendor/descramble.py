"""Offline decoder from duanyudan86/mt8516-speaker-firmware @ 47bace1 (MIT)."""

import hashlib
from pathlib import Path

PAGE_DATA_SIZE = 2048
PAGE_OOB_SIZE = 64
PAGE_RAW_SIZE = PAGE_DATA_SIZE + PAGE_OOB_SIZE  # 2112
SECTOR_DATA_SIZE = 1024
SECTOR_RAW_SIZE = 1056
PAGES_PER_BLOCK = 64
EXPECTED_RAW_SIZE = 65536 * PAGE_RAW_SIZE  # 138,412,032 bytes

# 15-byte initial state for x^120 + x^8 + 1 byte-parallel Fibonacci LFSR
LFSR_SEED = bytes([
    0xCF, 0x7E, 0xD4, 0x20, 0x5F, 0x58, 0x38, 0x3A,
    0x92, 0x93, 0x2D, 0xAD, 0xDD, 0xBD, 0x99,
])

# Per-page-in-block PRBS-15 byte offsets for MT8516/MT8167 NFI
LFSR_OFFSETS = (
    0,      5693, 28321, 29030,  1711, 28882, 14856, 17359,
    29737, 14491, 23235,  3360, 27462,  6838,  5487, 28646,
    18160,  9441, 15475, 23624, 14445,  1675, 23915,  2149,
    3519,  31403, 20014,  2519, 29862, 23465, 32357, 23505,
    19582, 30006, 16819, 27825, 22778,  8483, 23298,  7454,
    2617,   5488,  6929,  1474,  2840, 29204,  6948, 21183,
    8533,  20129, 23094, 31319, 29802, 32271, 22599, 26911,
    7750,  16472, 29901, 29367, 30245, 16631, 23635,  3500,
)


def build_sector_masks() -> list[int]:
    """Precompute 64 little-endian integer XOR masks (each 1,056 bytes wide)."""
    state = bytearray(LFSR_SEED)
    tail = 0
    cycle_len = 32767
    seq = bytearray(cycle_len + SECTOR_RAW_SIZE)
    for i in range(len(seq)):
        out = state[tail]
        front = tail
        tail = (tail + 1) % 15
        state[front] = out ^ state[tail]
        seq[i] = out

    masks: list[int] = []
    for offs in LFSR_OFFSETS:
        chunk = bytes(seq[offs : offs + SECTOR_RAW_SIZE])
        masks.append(int.from_bytes(chunk, "little"))
    return masks


def descramble_image(input_path: Path, output_path: Path, allow_partial: bool) -> tuple[int, int, str]:
    """Descramble raw NAND dump into output_path and return (total_bytes, pages, sha256)."""
    raw_size = input_path.stat().st_size
    if raw_size != EXPECTED_RAW_SIZE and not allow_partial:
        raise ValueError(
            f"Unexpected raw dump size: {raw_size} bytes "
            f"(expected {EXPECTED_RAW_SIZE} bytes; pass --allow-partial to override)"
        )
    if raw_size < PAGE_RAW_SIZE:
        raise ValueError(f"Input file too small: {raw_size} bytes")

    masks = build_sector_masks()
    empty_raw_page = b"\xff" * PAGE_RAW_SIZE
    empty_data_page = b"\xff" * PAGE_DATA_SIZE

    sha = hashlib.sha256()
    num_pages = raw_size // PAGE_RAW_SIZE
    total_written = 0
    erased_pages = 0

    output_path.parent.mkdir(parents=True, exist_ok=True)
    with input_path.open("rb") as fi, output_path.open("wb") as fo:
        for p in range(num_pages):
            raw_page = fi.read(PAGE_RAW_SIZE)
            if len(raw_page) < PAGE_RAW_SIZE:
                break
            if raw_page == empty_raw_page:
                out_page = empty_data_page
                erased_pages += 1
            else:
                mask = masks[p % PAGES_PER_BLOCK]
                sec0 = int.from_bytes(raw_page[0:SECTOR_RAW_SIZE], "little") ^ mask
                sec1 = int.from_bytes(raw_page[SECTOR_RAW_SIZE:PAGE_RAW_SIZE], "little") ^ mask
                dec0 = sec0.to_bytes(SECTOR_RAW_SIZE, "little")
                dec1 = sec1.to_bytes(SECTOR_RAW_SIZE, "little")
                out_page = dec0[:SECTOR_DATA_SIZE] + dec1[:SECTOR_DATA_SIZE]
            fo.write(out_page)
            sha.update(out_page)
            total_written += len(out_page)

    print(
        f"Descrambled {num_pages} pages ({erased_pages} empty all-0xFF pages skipped) "
        f"-> {output_path} ({total_written:,} bytes)"
    )
    print(f"SHA256: {sha.hexdigest()}")
    return total_written, num_pages, sha.hexdigest()
