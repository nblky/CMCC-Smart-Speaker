"""Offline CMCC-S1 AXG clock study, limited to one known stock USB TPL."""

import argparse
import hashlib
import json
import struct
from pathlib import Path


STOCK_SHA256 = '843db51d12d64bdf9a60bd5fb8a00c6e03d9f295ee294f415e6d83576d657aa5'
TPL_SIZE = 0x9A400
OPP_START = 0xF854
OPP_END = 0xF884
PLL_START = 0xA6FC
PWM_START = 0xF910
EE_PWM_START = 0xEFE8
STOCK = [(100, 1000), (250, 1000), (500, 1000), (667, 1000), (1000, 1000), (1200, 1050)]
# The compiled BL301 copies exactly 48 bytes. The next word is live state.
# Free the 667 MHz slot so that only the final rate varies between trials.
BASE = [*STOCK[:3], *STOCK[4:]]
PROFILES = range(1296, 1489, 24)
# BL301 writes the same duty code to B and D. The higher pair matches BL2
# startup, where VCCK is set to 1100 mV and VDDEE to 1050 mV.
POWER_CODES = {1050: 0x090013, 1100: 0x040018}


def trial_name(mhz, mv):
    suffix = '' if mv == 1050 else f'-{mv}mV'
    return f'CMCC-S1-{mhz}{suffix}-RAM-ONLY.usb.tpl'


def require(condition, message):
    if not condition:
        raise ValueError(message)


def sha(data):
    return hashlib.sha256(data).digest()


def validate_fip(tpl):
    require(len(tpl) == TPL_SIZE, 'Unexpected TPL length')
    require(sha(tpl[0x10:0x3FE0]) == tpl[0x3FE0:0x4000], 'FIP table hash mismatch')
    for name, entry in [('BL30', 0x30), ('BL31', 0x58), ('BL33', 0xA8)]:
        offset, size = struct.unpack_from('<QQ', tpl, entry)
        image = tpl[offset:offset + size]
        require(len(image) == size and image[0x10:0x14] == b'@AML', name + ' header mismatch')
        length, start = struct.unpack_from('<QQ', image, 0x20)
        require(start == 0x290 and start + length == size, name + ' length mismatch')
        require(sha(image[start:]) == image[0x30:0x50], name + ' payload digest mismatch')
        require(sha(image[0x10:0x270]) == image[0x270:0x290], name + ' header digest mismatch')


def read_opps(tpl):
    entries = struct.iter_unpack('<II', tpl[OPP_START:OPP_END])
    return [(hz / 1_000_000, mv) for hz, mv in entries]


def check_clocks(tpl, profile):
    # BL30 selects the last SYS_PLL entry at or below the requested rate.
    pll = {}
    for hz, m, n, od in struct.iter_unpack('<IHBB', tpl[PLL_START:0xA7A4]):
        require(hz * n * (1 << od) == 24_000_000 * m, 'PLL divisor mismatch')
        pll[hz // 1_000_000] = m
    require(list(pll) == list(range(1008, 1489, 24)), 'Unexpected PLL table')
    pwm = {mv: code for code, mv in struct.iter_unpack('<II', tpl[PWM_START:0xF9F8])}
    ee = dict(struct.iter_unpack('<II', tpl[EE_PWM_START:EE_PWM_START + 29 * 8]))
    for mv, code in POWER_CODES.items():
        require(pwm[mv] == code and ee[code] == mv - 50, 'Unexpected paired PWM mapping')
    for mhz, mv in profile:
        require(mv in pwm and mv <= 1100 and ee[pwm[mv]] <= 1050, 'Unsupported voltage')
        if mhz > 1000:
            require(mhz in pll, 'Missing PLL setting')
    return pll


def make_trial(stock, maximum, mv=1050):
    require(sha(stock).hex() == STOCK_SHA256, 'Unknown firmware revision')
    validate_fip(stock)
    require(maximum in PROFILES and mv in POWER_CODES, 'Unsupported trial setting')
    profile = [*BASE, (maximum, mv)]
    require(len(profile) * 8 == OPP_END - OPP_START, 'Invalid OPP count')
    check_clocks(stock, profile)
    require(read_opps(stock) == STOCK, 'Stock DVFS table mismatch')
    trial = bytearray(stock)
    for i, (mhz, mv) in enumerate(profile):
        struct.pack_into('<II', trial, OPP_START + i * 8, mhz * 1_000_000, mv)
    trial[0x4030:0x4050] = sha(trial[0x4290:0x11800])
    trial[0x4270:0x4290] = sha(trial[0x4010:0x4270])
    validate_fip(trial)
    require(read_opps(trial) == profile, 'Trial DVFS table mismatch')
    return bytes(trial)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('stock_tpl', type=Path)
    parser.add_argument('output', type=Path)
    parser.add_argument('--mhz', type=int, default=1296, choices=PROFILES)
    parser.add_argument('--mv', type=int, default=1050, choices=POWER_CODES)
    args = parser.parse_args()
    stock = args.stock_tpl.read_bytes()
    trial = make_trial(stock, args.mhz, args.mv)
    dest = args.output / trial_name(args.mhz, args.mv)
    if not dest.exists():
        with dest.open('xb') as output:
            output.write(trial)
    require(dest.read_bytes() == trial, 'Output file differs from the calculated trial')
    print(json.dumps({
        'validation': 'Offline FIP and BL30/31/33 header and payload hashes verified.',
        'stock_sha256': STOCK_SHA256,
        'trial_sha256': sha(trial).hex(),
        'stock_mhz_mv': STOCK,
        'trial_mhz_mv': read_opps(trial),
        'target_pwm_code': hex(POWER_CODES[args.mv]),
        'sys_pll_mhz': list(range(1008, 1489, 24)),
    }, indent=2))


if __name__ == '__main__':
    main()
