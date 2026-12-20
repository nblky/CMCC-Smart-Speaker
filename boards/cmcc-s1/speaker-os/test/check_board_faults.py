#!/usr/bin/env python3
# SPDX-License-Identifier: GPL-2.0-only
"""Negative tests on disposable copies of the compiled DTB. Never touch S1."""
import argparse
from pathlib import Path
import shutil
import subprocess
import tempfile

from board_contract import verify_board


def check_faults(original, *, dual_radio=False):
    count = verify_board(original, dual_radio=dual_radio)
    print(f'{count} S1 DTB properties and provider references OK')
    radio_faults = [
        ('/soc/bus@ffd00000/serial@24000', 'status', ['-t', 's', 'okay']),
        ('/soc/bus@ffd00000/serial@24000', 'cmcc,aic-clocks', ['-d']),
        ('/soc/bus@ffe00000/mmc@5000', 'cmcc,combo-uart', ['-d']),
        ('/aliases', 'serial1', ['-d']),
    ] if dual_radio else []
    with tempfile.TemporaryDirectory() as directory:
        broken = Path(directory) / 'copy.dtb'
        for node, prop, options in radio_faults + [
                ('/memory@0', 'reg', ['-t', 'x', '0', '0', '0', '20000000']),
                ('/reserved-memory/secmon@5000000', 'no-map', ['-d']),
                ('/keys/button-volume-up', 'press-threshold-microvolt', ['-t', 'u', '1100000']),
                ('/keys/button-volume-down', 'linux,code', ['-t', 'u', '115']),
                ('/soc/bus@ff800000/i2c@5000/led-controller@3c/led@1', 'reg', ['-t', 'u', '2']),
                ('/soc/bus@ff800000/adc@9000', 'vref-supply', ['-d']),
                ('/soc/bus@ffd00000/i2c@1e000/audio-codec@2a', 'reset-gpios', ['-d']),
                ('/soc/audio-controller@ff632000', 'pinctrl-0', ['-t', 'u', '1']),
                ('/soc/bus@ff634000/pinctrl@480/pdm_din3/mux', 'groups', ['-t', 's', 'pdm_din1']),
                ('/audio-controller-2', 'clocks', ['-t', 'u', '0']),
                ('/sound', 'assigned-clock-rates', ['-t', 'u', '589824000', '270950400', '390000000']),
                ('/sound/dai-link-2', 'mclk-fs', ['-t', 'u', '128']),
                ('/soc/bus@ff642000/audio-controller@480', 'status', ['-t', 's', 'okay']),
                ('/sound/dai-link-3', 'sound-dai', ['-t', 'u', '0']),
                ('/soc/bus@ff642000/audio-controller@3c0', 'status', ['-t', 's', 'disabled']),
                ('/scpi', 'shmem', ['-d']),
                ('/thermal-zones/aml_thermal', 'polling-delay-passive', ['-t', 'u', '10000']),
                ('/thermal-zones/aml_thermal/trips/critical', 'temperature', ['-t', 'u', '125000']),
                ('/soc/bus@ffd00000/serial@24000', 'uart-has-rtscts', ['-d']),
                ('/soc/bus@ffd00000/serial@24000/bluetooth', 'enable-gpios', ['-d']),
                ('/wifi32k', 'pwms', ['-d']),
                ('/sdio-pwrseq', 'post-power-on-delay-ms', ['-t', 'u', '0']),
                ('/soc/bus@ffe00000/mmc@5000', 'bus-width', ['-t', 'u', '1']),
                ('/soc/bus@ffe00000/mmc@7000', 'status', ['-t', 's', 'okay']),
                ('/soc/bus@ffe00000/phy@9020', 'compatible', ['-t', 's', 'amlogic,meson-g12a-usb2-phy']),
                ('/soc/usb@ffe09080/usb@ff400000', 'phys', ['-t', 'u', '1']),
                ('/soc/usb@ffe09080/usb@ff400000', 'dr_mode', ['-t', 's', 'host'])]:
            shutil.copyfile(original, broken)
            subprocess.run(['fdtput', *options[:2], broken, node, prop, *options[2:]], check=True)
            try:
                verify_board(broken, dual_radio=dual_radio)
            except ValueError as error:
                if node not in str(error) or prop not in str(error):
                    raise
                print('Rejected:', node, prop)
            else:
                raise ValueError(f'Accepted bad S1 DTB: {node} {prop}')


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('dtb', type=Path)
    parser.add_argument('--dual-radio', action='store_true')
    args = parser.parse_args()
    check_faults(args.dtb, dual_radio=args.dual_radio)
