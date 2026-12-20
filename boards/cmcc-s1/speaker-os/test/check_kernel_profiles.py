#!/usr/bin/env python3
# SPDX-License-Identifier: GPL-2.0-only
"""Check all three final S1 Kconfigs and fault-inject only into temporary copies."""
import argparse
from pathlib import Path
import subprocess
import tempfile

SCRIPT = Path(__file__).resolve().parents[1] / 'kernel.sh'
PROFILES = {
    'kernel': ('speaker-os', ('-COMMON_CLK_AXG_AUDIO', '-PINCTRL_MESON_AXG', '-MTD_NAND_MESON',
                             '+INPUT_UINPUT', '+MMC_BLOCK', '+SND_MESON_AXG_SPDIFOUT', '+VT', '-BT_HCIUART_RTL')),
    'trial/kernel': ('speaker-os-trial', ('+MTD_NAND_MESON', '+MTD_UBI', '+MODULES', '-PHY_MESON_GXL_USB2',
                                         '-USB_DWC3_MESON_G12A', '-PWRSEQ_SIMPLE', '-SENSORS_ARM_SCPI')),
    'virt': ('speaker-os-virt', ('-INPUT_UINPUT', '-VIRTIO_BLK', '-SND_DUMMY', '-MTD_NAND_NANDSIM')),
}


def verify(out):
    with tempfile.TemporaryDirectory() as tmp:
        copy = Path(tmp) / 'test.config'
        for directory, (name, faults) in PROFILES.items():
            config = out / directory / '.config'
            if directory != 'virt' and (out/'kernel/radio.sha256').is_file():
                name += '-radio'
                faults = tuple(f for f in faults if f != '+MODULES') + (
                    '-MODULES', '-MODULE_SIG_FORCE', '-BT_HCIUART_H4', '+MODULE_UNLOAD')
            subprocess.run(['sh', SCRIPT, 'check', config, name], check=True)
            print(name, 'OK')
            text = config.read_text()
            for fault in faults:
                symbol = 'CONFIG_' + fault[1:]
                line = symbol + '=y\n'
                copy.write_text(text.replace(line, '') if fault[0] == '-' else text + line)
                proc = subprocess.run(['sh', SCRIPT, 'check', copy, name], capture_output=True, text=True)
                if proc.returncode != 1 or not proc.stderr.rstrip().endswith(' ' + symbol):
                    raise ValueError(f'{name} did not reject {fault}: {proc.stderr}')
                print('Rejected:', name, fault)


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('out', type=Path)
    verify(parser.parse_args().out)
