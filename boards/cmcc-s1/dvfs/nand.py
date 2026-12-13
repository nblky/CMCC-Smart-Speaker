"""Build offline S1 TPL backup and first-block images from a verified NAND dump."""

import argparse
import json
import zlib
from pathlib import Path

from analyze import TPL_SIZE, bl301_profile, make_bl301, require, sha, validate_fip


BL2_SHA256 = '251c0f9b0212c5acc07b7d2700dc14ed0e6a6a3e910cce491cb065f96dfc0bf1'
DUMP_SHA256 = '6100775390d6c383aa3f8f56afc3676b75dacbcca165b4c73c318e5f5345c369'
TESTED_SHA256 = '35df8458f3ac17965598c5f5b40e83cfdb6310908fb5c28a2afb97e3df8d99d0'
PAGE = 2048
BLOCK = 64 * PAGE
SLOT = 1024 * PAGE
BASE = 4096 * PAGE
SLOTS = 4


def describe(data):
    return {'bytes': len(data), 'sha256': sha(data).hex(), 'crc32': f'{zlib.crc32(data):08x}'}


def prepare(bl2, dump, code):
    require(sha(bl2).hex() == BL2_SHA256, 'Unknown NAND BL2')
    require(len(dump) == SLOTS * SLOT and sha(dump).hex() == DUMP_SHA256,
            'Expected the known S1 NAND layout with one populated TPL slot')
    stock = dump[:TPL_SIZE]
    trial = make_bl301(stock, 1488, code)
    require(sha(trial).hex() == TESTED_SHA256, 'Candidate differs from RAM-tested TPL')
    require(trial[BLOCK:] == stock[BLOCK:], 'Change exceeds the first erase block')

    # Include the original 1 KiB following the FIP in its final NAND page.
    backup = dump[:(TPL_SIZE + PAGE - 1) // PAGE * PAGE]
    require(dump[len(backup):] == b'\xff' * (len(dump) - len(backup)),
            'Unexpected data beyond the first FIP')
    staged = bytearray(dump)
    staged[SLOT:SLOT + len(backup)] = backup
    validate_fip(staged[SLOT:SLOT + TPL_SIZE])
    require(staged[:SLOT] == staged[SLOT:2 * SLOT], 'Stock slot copy mismatch')
    installed = staged.copy()
    installed[:BLOCK] = trial[:BLOCK]
    validate_fip(installed[:TPL_SIZE])
    require(installed[:TPL_SIZE] == trial and installed[BLOCK:] == staged[BLOCK:],
            'Unexpected change to staged NAND')
    restored = dump[:BLOCK] + installed[BLOCK:]
    require(restored == staged, 'Primary rollback mismatch')
    pages = [i // PAGE for i in range(0, BLOCK, PAGE) if trial[i:i + PAGE] != stock[i:i + PAGE]]
    require(pages == [8, 29, 31], 'Unexpected BL30 page changes')
    files = {
        'stock-slot1-pages.bin': backup,
        'stock-slot0-block0.bin': dump[:BLOCK],
        'bl301-1488-slot0-block0.bin': trial[:BLOCK],
    }
    report = {
        'board': 'cmcc-s1', 'validation': 'offline simulation',
        'geometry': {'base': BASE, 'slot_bytes': SLOT, 'slots': SLOTS,
                     'page_bytes': PAGE, 'erase_bytes': BLOCK},
        'bl2': describe(bl2), 'original_tpl_partition': describe(dump),
        'profile_mhz_mv': bl301_profile(1488), 'changed_pages': pages,
        'changed_bytes': sum(a != b for a, b in zip(stock, trial)),
        'files': {name: describe(data) for name, data in files.items()},
        'expected': {'with_backup': describe(staged), 'with_candidate': describe(installed),
                     'restored_with_backup': describe(restored), 'candidate_fip': describe(trial)},
    }
    return files, report


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('bl2', type=Path, help='48 KiB BL2 read by the factory bootloader')
    parser.add_argument('tpl', type=Path, help='Full 8 MiB TPL partition, ECC corrected without OOB')
    parser.add_argument('getter', type=Path, help='Compiled BL301 dvfs.bin')
    parser.add_argument('output', type=Path)
    args = parser.parse_args()
    files, report = prepare(args.bl2.read_bytes(), args.tpl.read_bytes(), args.getter.read_bytes())
    files['manifest.json'] = (json.dumps(report, indent=2) + '\n').encode()
    args.output.mkdir(mode=0o700, parents=True, exist_ok=True)
    for name, data in files.items():
        path = args.output / name
        if not path.exists():
            with path.open('xb') as stream:
                stream.write(data)
        require(path.read_bytes() == data, f'Output differs from verified data: {name}')
    print(args.output / 'manifest.json')


if __name__ == '__main__':
    main()
