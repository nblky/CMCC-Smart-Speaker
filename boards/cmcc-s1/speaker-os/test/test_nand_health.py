# SPDX-License-Identifier: GPL-2.0-only
import json
import unittest
from unittest.mock import Mock

from nand_health import verify_bad_data, volumes
from usb_board import dashboard, extract

BOOT = '''SMP: Total of 4 processors activated.
Amlogic Meson AXG
nand: 256 MiB
S1 thermal: CPU limits by frequency, 9 OPPs
Memory: 223604K/262144K available (6336K kernel code, 36996K reserved, 0K cma-reserved)
ubi0: attached mtd3 (name "system", size 98 MiB)
ubi0: good PEBs: 784, bad PEBs: 0, corrupted PEBs: 0
ubi1: attached mtd4 (name "data", size 107 MiB)
ubi1: good PEBs: 854, bad PEBs: 2, corrupted PEBs: 0
'''


class NandHealthTests(unittest.TestCase):
    def test_real_board_fields_only(self):
        stats = dict(cpu=dict(freq_khz=[500000]*4, governor='schedutil', hardware_max_khz=1488000,
                              max_khz=1200000, rate_limit_us=5000), mem=dict(available_kb=128000, total_kb=225596),
                     temps=[dict(name='aml_thermal', c=33), dict(name='private', c=72)], net='private')
        record = extract(BOOT + 'UUID: private\n', stats)
        self.assertNotIn('private', json.dumps(record))
        self.assertEqual(record['thermalC'], 33)
        self.assertEqual(record['volumes']['data']['bad'], 2)
        self.assertNotIn('stageFreeBytes', record)
        for bad in (BOOT + BOOT, BOOT.replace('854', '853'), BOOT.replace('mtd4', 'mtd3'),
                    BOOT.replace('ubi1', 'ubi0'), BOOT.replace('data', 'backup'), BOOT.replace('9 OPPs', '404 OPPs')):
            with self.assertRaises(ValueError):
                extract(bad, stats)
        stats['cpu']['freq_khz'].pop()
        with self.assertRaises(ValueError):
            extract(BOOT, stats)

    def test_volume_attachment_order_in_recovery(self):
        recovery = BOOT.replace('mtd3', 'mtd5').replace('mtd4', 'mtd6').replace('ubi1', 'tmp').replace(
            'ubi0', 'ubi1').replace('tmp', 'ubi0').replace('"system"', '"NAND simulator partition 5"').replace(
            '"data"', '"NAND simulator partition 6"')
        self.assertEqual(volumes(recovery, simulation=True)['data']['ubi'], 0)
        text = ('cmcc_test=install nandsim.badblocks=1192,1600\n'
                'S1-OS verified 256 MiB disposable NAND and S1 partition geometry\n' + recovery +
                'mismatched confirmation refused\nsimulated boot write failure retained package\n'
                'boot and system read back, misc cleared, settings retained\nCMCC_S1_OS_OK\n')
        self.assertEqual(verify_bad_data(text, 'install')['data']['bad'], 2)
        for bad in (text.replace('854, bad PEBs: 2', '856, bad PEBs: 0'), text.replace('corrupted PEBs: 0', 'corrupted PEBs: 1'),
                    text.replace('1192', '1200'), text.replace('settings retained', 'lost'), text + 'Kernel panic'):
            with self.assertRaises(ValueError):
                verify_bad_data(bad, 'install')

    def test_only_dashboard_queries(self):
        conn = Mock()
        response = conn.getresponse.return_value
        response.status = 200
        response.read.return_value = json.dumps(BOOT).encode()
        self.assertEqual(dashboard(conn, 'diag'), BOOT)
        conn.request.assert_called_once_with('POST', '/api/diag', b'{"name":"log"}',
                                             {'Content-Type': 'application/json', 'X-CMCC-Request': '1'})
        with self.assertRaises(KeyError):
            dashboard(conn, 'diagnostics-save')
        self.assertEqual(conn.request.call_count, 1)
        for response.status, response.read.return_value in [(302, b'{}'), (401, b'{}'), (200, b' ' * 131073)]:
            with self.assertRaises(ValueError):
                dashboard(conn, 'telemetry')


if __name__ == '__main__':
    unittest.main()
