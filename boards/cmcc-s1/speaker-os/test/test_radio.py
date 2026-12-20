#!/usr/bin/env python3
# SPDX-License-Identifier: GPL-2.0-only
"""Replay S1 SDIO modaliases through the kernel selector and the init script."""
import os
from pathlib import Path
import subprocess
import tempfile
import unittest

BOARD = Path(__file__).resolve().parents[1]
WIFI = 'sdio:c07vC8A1d0082'
BSP = 'sdio:c07vC8A1d0182'
MODULES = ['insmod /lib/modules/aic8800_' + name + '.ko' for name in ('bsp', 'fdrv', 'btlpm')]
CARD = 'sys/bus/sdio/devices/mmc1:0001:'
RF = 'sys/devices/platform/aic-bt/rfkill/rfkill2/'
HCI = 'sys/class/bluetooth/hci0'


class RadioSelection(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.tmp = tempfile.TemporaryDirectory()
        cls.selector = Path(cls.tmp.name) / 'select'
        subprocess.run(['cc', '-Wall', '-Werror', '-I', BOARD/'radio', '-x', 'c', '-',
                        '-o', cls.selector], check=True, text=True, input=r'''
#include <stdio.h>
#define SDIO_CLASS_WLAN 7
struct sdio_func { unsigned num, class, vendor, device; };
#include "combo.h"
int main(int argc, char **argv) {
    struct sdio_func f[2] = {{.num=1}, {.num=2}};
    for (unsigned i = 0; i < 2; ++i) {
        if (!argv[i+1][0]) continue;
        if (sscanf(argv[i+1], "sdio:c%2xv%4xd%4x", &f[i].class,
                   &f[i].vendor, &f[i].device) != 3) return 1;
    }
    if (s1_combo_id(f+1, NULL) != S1_UNKNOWN) return 2;
    switch (s1_combo_id(f, argv[2][0] ? f+1 : NULL)) {
    case S1_RTL8723DS: puts("rtl8723ds"); break;
    case S1_AIC8800D80: puts("aic8800d80"); break;
    case S1_AIC8800D40N: puts("aic8800d40n"); break;
    default: puts("unknown");
    }
}
''')

    @classmethod
    def tearDownClass(cls):
        cls.tmp.cleanup()

    def run_card(self, first='', second='', expect='unknown', error='', foreign=False,
                 linked=False, late=False):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)

            def put(name, data=''):
                path = root/name
                path.parent.mkdir(parents=True, exist_ok=True)
                path.write_text(data + '\n')
                return path

            chip = subprocess.check_output([self.selector, first, '' if foreign else second],
                                           text=True).strip()
            self.assertEqual(chip, 'unknown' if expect == 'absent' else expect)
            if first:
                put(CARD+'1/modalias', first)
            if second:
                peer = CARD.replace('mmc1', 'mmc2') if foreign else CARD
                put('late' if late else peer+'2/modalias', second)
            put('run/commands').write_text('')
            put('dev/ttyAML1')
            if error != 'wlan':
                put('sys/class/net/wlan0/uevent')
            if error != 'rfkill':
                put(RF+'type', 'bluetooth')
                put(RF+'state', '0')
            unrelated = put('sys/class/rfkill/rfkill0/state', '0')
            put('sys/class/rfkill/rfkill0/type', 'bluetooth')
            if linked:
                put(HCI+'/uevent')
            for tool, body in {
                'insmod': 'echo "insmod $*" >> run/commands\n[ "$FAIL" != "$1" ]',
                'logger': 'echo "$*" >> run/log',
                'sleep': 'if [ -e late ]; then mkdir -p '+CARD+'2; mv late '+CARD+'2/modalias; fi',
                'start-stop-daemon': 'echo "attach $*" >> run/commands\nmkdir -p '+HCI,
            }.items():
                put('bin/'+tool, '#!/bin/sh\n'+body).chmod(0o755)
            script = (BOARD/'S38cmcc-s1-radio').read_text()
            for prefix in ('/run/', '/sys/', '/dev/'):
                script = script.replace(prefix, '.'+prefix)
            proc = subprocess.run(['sh', put('radio', script), 'start'], cwd=root,
                                  env=dict(os.environ, PATH=f'{root}/bin:/usr/bin:/bin', FAIL=error),
                                  timeout=6)
            self.assertEqual(proc.returncode, int(bool(error)))
            self.assertEqual((root/'run/cmcc-s1-radio').read_text().strip(), expect)
            self.assertEqual(unrelated.read_text(), '0\n')
            commands = (root/'run/commands').read_text().splitlines()
            if not expect.startswith('aic'):
                self.assertEqual(commands, [])
            elif error.startswith('/lib/'):
                self.assertEqual(commands, MODULES[:MODULES.index('insmod '+error)+1])
            elif linked or error:
                self.assertEqual(commands, MODULES)
            else:
                self.assertEqual(commands[:-1], MODULES)
                self.assertEqual((root/RF/'state').read_text(), '1\n')
                self.assertIn('hciattach', commands[-1])
                self.assertTrue(commands[-1].endswith('1500000 ./dev/ttyAML1 any 1500000 flow nosleep'))

    def test_stock_never_touches_h4(self):
        for device in ('D723', 'D724'):
            self.run_card('sdio:c00v024Cd'+device, expect='rtl8723ds')

    def test_aic(self):
        self.run_card(WIFI, BSP, 'aic8800d80')
        self.run_card(WIFI, BSP, 'aic8800d80', late=True)
        self.run_card(WIFI, BSP, 'aic8800d80', linked=True)
        for device in ('9084', '9085', '9086'):
            self.run_card('sdio:c07vC8A1d'+device, expect='aic8800d40n')

    def test_fail_closed(self):
        self.run_card(expect='absent')
        self.run_card(WIFI, expect='absent')
        self.run_card(second=BSP, expect='absent')
        self.run_card(WIFI, BSP, 'absent', foreign=True)
        self.run_card(BSP, WIFI)
        self.run_card(WIFI, 'sdio:c07vC8A1d0183')
        self.run_card(WIFI, 'sdio:c07vFFFFd0182')
        self.run_card('sdio:c02vC8A1d0082', BSP)
        self.run_card('sdio:c07vC8A1dFFFF')

    def test_no_attach_on_init_failure(self):
        for error in ['wlan', 'rfkill'] + [line.split()[1] for line in MODULES]:
            self.run_card(WIFI, BSP, 'aic8800d80', error=error)


if __name__ == '__main__':
    unittest.main()
