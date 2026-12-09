"""Check ECC and logical hashes of CMCC_SL1 boot regions in a raw NAND dump."""

import argparse
import hashlib
import json
import sys
from pathlib import Path

import bchlib
from vendor.descramble import (
    EXPECTED_RAW_SIZE,
    PAGE_DATA_SIZE,
    PAGE_RAW_SIZE,
    PAGES_PER_BLOCK,
    SECTOR_DATA_SIZE,
    SECTOR_RAW_SIZE,
    build_sector_masks,
)

BASELINE = Path(__file__).resolve().parents[1] / "baseline" / "partitions.json"
BOOT_REGIONS = ("pgpt", "UBOOT", "BOOTIMG1", "TEE1")
FDM_BYTES = 8
ERASED_RAW_PAGE = b"\xff" * PAGE_RAW_SIZE
ERASED_DATA_PAGE = b"\xff" * PAGE_DATA_SIZE


def verify_region(source, region, masks, decoder):
    name = region["name"]
    start = region["start"] // PAGE_DATA_SIZE
    end = region["end_exclusive"] // PAGE_DATA_SIZE
    source.seek(start * PAGE_RAW_SIZE)
    protected_bytes = SECTOR_DATA_SIZE + FDM_BYTES
    parity_end = protected_bytes + decoder.ecc_bytes
    digest = hashlib.sha256()
    programmed_pages = 0
    corrected_bits = 0

    for page_index in range(start, end):
        page = source.read(PAGE_RAW_SIZE)
        if len(page) != PAGE_RAW_SIZE:
            raise ValueError(f"{name} page {page_index}: incomplete raw page")
        if page == ERASED_RAW_PAGE:
            digest.update(ERASED_DATA_PAGE)
            continue

        programmed_pages += 1
        mask = masks[page_index % PAGES_PER_BLOCK]
        for offset in range(0, PAGE_RAW_SIZE, SECTOR_RAW_SIZE):
            raw_sector = page[offset:offset + SECTOR_RAW_SIZE]
            sector = (int.from_bytes(raw_sector, "little") ^ mask).to_bytes(SECTOR_RAW_SIZE, "little")
            payload = bytearray(sector[:protected_bytes])
            parity = bytearray(sector[protected_bytes:parity_end])
            corrected = decoder.decode(payload, parity)
            if corrected < 0:
                sector_index = offset // SECTOR_RAW_SIZE
                raise ValueError(f"{name} page {page_index} sector {sector_index}: uncorrectable BCH")
            if corrected:
                decoder.correct(payload, parity)
                corrected_bits += corrected
            digest.update(payload[:SECTOR_DATA_SIZE])

    if digest.hexdigest() != region["sha256"]:
        raise ValueError(f"{name}: logical SHA-256 mismatch after BCH correction")
    return {
        "region": name,
        "programmed_pages": programmed_pages,
        "erased_pages": end - start - programmed_pages,
        "corrected_bits": corrected_bits,
        "sha256": digest.hexdigest(),
    }


def verify(raw):
    baseline = json.loads(BASELINE.read_text())
    regions = {region["name"]: region for region in baseline["partitions"]}
    masks = build_sector_masks()
    decoder = bchlib.BCH(t=12, prim_poly=0x4443, swap_bits=True)
    with raw.open("rb") as source:
        if source.seek(0, 2) != EXPECTED_RAW_SIZE:
            raise ValueError("expected a full 128 MiB main area with 64 OOB bytes per page")
        return [verify_region(source, regions[name], masks, decoder) for name in BOOT_REGIONS]


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("raw", type=Path, help="raw NAND image with 2112-byte pages from this CMCC_SL1")
    args = parser.parse_args()
    try:
        print(json.dumps(verify(args.raw), indent=2))
    except (OSError, ValueError) as error:
        sys.exit(str(error))
