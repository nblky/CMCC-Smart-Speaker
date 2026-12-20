# SPDX-License-Identifier: GPL-2.0-only
import unittest

from isolated import check_run, usb_target


OUTPUT = '''bundle.tar: OK
cmcc-sserverd anonKiB=32 peakRssKiB=400 threads=1
negative.pcm hits=0 audioMs=4096 elapsedUs=4081234 maxAckLagUs=5000
positive.pcm hits=1 audioMs=3072 elapsedUs=3056310 maxAckLagUs=3000
positive.pcm hits=1 audioMs=3072 elapsedUs=3056533 maxAckLagUs=4100
cmcc-kws anonKiB=10800 peakRssKiB=23800 threads=1
KWS cpuUs=571200
CMCC_S1_ISOLATED_OK
'''


class IsolatedTests(unittest.TestCase):
    def test_reject_missing_or_synthetic_usb_results(self):
        simulated = 'FIXTURE ONLY\n' + OUTPUT
        self.assertEqual(check_run(simulated, True), check_run(OUTPUT, False))
        self.assertEqual(check_run(OUTPUT, False), dict(audioMs=10240, cpuUs=571200, maxAckLagUs=5000))
        for report in (simulated, OUTPUT * 2, OUTPUT.replace('hits=0', 'hits=1'),
                       OUTPUT.replace('maxAckLagUs=5000', 'maxAckLagUs=1024000'),
                       OUTPUT.replace('4081234', '408'), OUTPUT.replace('threads=1', 'threads=3'),
                       OUTPUT.replace('23800', '99000'), OUTPUT.replace('bundle.tar: OK', ''),
                       OUTPUT.replace('CMCC_S1_ISOLATED_OK', '')):
            with self.assertRaises(ValueError):
                check_run(report, False)

    def test_no_transfer_to_wrong_or_unpaired_device(self):
        api = {'state': dict(model='CMCC-S1', version='dev', usbIP='192.168.78.1'),
               'security': dict(usb=True, sshRunning=True, ssh='usb'),
               'firmware-status': dict(bootMode='nand', upgrade=dict(installedVersion='dev'),
                                       partitions=dict(boot=15 << 20, system=98 << 20, data=107 << 20))}
        usb_target(api.__getitem__)
        for route, key, bad in [('security', 'usb', False), ('security', 'sshRunning', False),
                                ('security', 'ssh', 'off'), ('state', 'model', 'CMCC-SL1'),
                                ('state', 'version', 'other'), ('state', 'usbIP', '127.0.0.1'),
                                ('firmware-status', 'bootMode', 'ram'), ('firmware-status', 'partitions', {})]:
            with self.subTest(route=route, key=key), self.assertRaises(ValueError):
                usb_target({**api, route: {**api[route], key: bad}}.__getitem__)


if __name__ == '__main__':
    unittest.main()
