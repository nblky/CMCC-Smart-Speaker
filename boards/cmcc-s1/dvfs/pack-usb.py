"""Build matched USB Burning Tool DVFS test and rollback images for S1 9657."""

import argparse
import subprocess
import tempfile
from pathlib import Path

from analyze import TPL_SIZE, require, sha, validate_fip
from nand import BLOCK, SLOT, TESTED_SHA256, prepare


HERE = Path(__file__).resolve().parent
MULTIDTB_SHA256 = 'c4aa33ec39cbece13771abe05b1df5e7d06674870996a6f32b66fe851fdc054c'
# Both profiles use the production kernel tested with six and nine SCPI OPPs.
BOOT_SHA256 = '0dd9c74c4d9106869efb42f5f1ada82ae9a07fe40713f85fa6954e1bd3d8adb6'


def payloads(root, multidtb):
    bl2 = (root / 'bl2-0.bin').read_bytes()
    dump = (root / 'tpl.bin').read_bytes()
    code = (root / 'diag/bl301/dvfs.bin').read_bytes()
    files, _ = prepare(bl2, dump, code)
    boot = (root / 'release/boot.img').read_bytes()
    require(sha(boot).hex() == BOOT_SHA256, 'Expected the tested S1 thermal kernel')
    require(sha(multidtb).hex() == MULTIDTB_SHA256, 'Unexpected factory partition table')
    common = {
        'DDR.USB': bl2,
        'UBOOT.USB': dump[:TPL_SIZE],
        'platform.conf': (HERE.parent / 'platform.conf').read_bytes(),
        'meson1.dtb': multidtb,
        'boot.PARTITION': boot,
    }
    # Keep the original final NAND page and round up to the USB transfer unit.
    # The factory store writer erases an entire slot before each write.
    unit = 64 * 1024
    stock = dump[:(TPL_SIZE + unit - 1) // unit * unit]
    require(stock.ljust(SLOT, b'\xff') == dump[:SLOT], 'Incomplete stock slot')
    trial = files['bl301-1488-slot0-block0.bin'] + stock[BLOCK:]
    validate_fip(trial[:TPL_SIZE])
    require(sha(trial[:TPL_SIZE]).hex() == TESTED_SHA256, 'Unexpected 1488 FIP')
    return {
        '1200-rollback': {**common, 'tpl.PARTITION': stock},
        '1488-test': {**common, 'tpl.PARTITION': trial},
    }


def build(packer, stage, name, items):
    work = stage / name
    source = work / 'source'
    source.mkdir(parents=True)
    unpacked = work / 'unpacked'
    unpacked.mkdir()
    for filename, data in items.items():
        (source / filename).write_bytes(data)
    image = stage / f'CMCC-S1-9657-DVFS-{name}.img'
    subprocess.run([
        'docker', 'run', '--rm', '--platform', 'linux/amd64', '--network', 'none',
        '-v', f'{packer}:/packer:ro', '-v', f'{HERE}/aml-burn.conf:/image.cfg:ro',
        '-v', f'{stage}:/out', '-w', f'/out/{name}', 'debian:trixie-slim',
        '/bin/sh', '-ec', '''
            /packer -r /image.cfg ./source "$1"
            /packer -c "$1"
            /packer -d "$1" ./unpacked
        ''', 'dvfs', f'/out/{image.name}',
    ], check=True)
    actual = {path.name: path.read_bytes() for path in unpacked.iterdir() if path.name != 'image.cfg'}
    require(actual == items, f'Unpacked payload mismatch in {image.name}')
    return image


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('root', type=Path, help='S1 NAND dump and matching diag and release directories')
    parser.add_argument('multidtb', type=Path, help='Stock boot-multidtb.img')
    parser.add_argument('packer', type=Path, help='Amlogic aml_image_v2_packer_new')
    args = parser.parse_args()
    packages = payloads(args.root, args.multidtb.read_bytes())
    output = args.root.resolve() / 'usb'
    output.mkdir(mode=0o700, exist_ok=True)
    with tempfile.TemporaryDirectory(dir=output) as tmp:
        stage = Path(tmp)
        images = [build(args.packer.resolve(strict=True), stage, name, items)
                  for name, items in packages.items()]
        sums = stage / 'SHA256SUMS'
        sums.write_text(''.join(f'{sha(p.read_bytes()).hex()}  {p.name}\n' for p in images))
        for path in [*images, sums]:
            path.replace(output / path.name)
            print(output / path.name)


if __name__ == '__main__':
    main()
