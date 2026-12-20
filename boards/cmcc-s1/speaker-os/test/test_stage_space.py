# SPDX-License-Identifier: GPL-2.0-only
import os
from pathlib import Path
import subprocess
import tempfile
import unittest

SCRIPT = Path(__file__).with_name('stage-space.sh')
MOUNT = 'ubi1:data /run/cmcc-s1-data ubifs rw,nosuid,nodev,noexec,noatime 0 0'
DF = ('Filesystem 1024-blocks Used Available Capacity Mounted on\n'
      'ubi1:data 98304 39655 58649 40% /run/cmcc-s1-data')


class StageSpaceTests(unittest.TestCase):
    def put(self, name, value):
        path = self.root / name
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(value + '\n')
        return path

    def setUp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.root = Path(directory.name)
        self.put('sys/firmware/devicetree/base/compatible', 'cmcc,cmcc-s1\0amlogic,meson-axg\0')
        self.put('proc/cmdline', 'ubi.mtd=system,2048 root=ubi0:rootfs ro private=do-not-print')
        self.put('proc/mounts', 'tmpfs /run tmpfs rw 0 0\n' + MOUNT)
        self.put('run/cmcc-settings-ready', '')
        self.put('sys/class/ubi/ubi1_0/name', 'data')
        self.put('sys/class/ubi/ubi1/mtd_num', '6')
        self.put('sys/class/ubi/ubi1/ro_mode', '0')
        self.put('sys/class/mtd/mtd6/name', 'data')
        self.put('sys/class/mtd/mtd6/size', '112197632')
        self.put('sys/class/mtd/mtd6/offset', '156237824')
        self.put('df-report', DF)
        self.put('df', '#!/bin/sh\n[ "$*" = "-Pk /run/cmcc-s1-data" ] || exit 2\n'
                       'cat df-report\n[ ! -e df-error ]').chmod(0o755)

    def check(self, status, size='55862704'):
        result = subprocess.run(['sh', SCRIPT, '--fixture', self.root, size], text=True, capture_output=True,
                                env={**os.environ, 'PATH': f"{self.root}:{os.environ['PATH']}"})
        self.assertEqual(result.returncode, status, result.stdout + result.stderr)
        self.assertTrue(result.stdout.startswith('FIXTURE ONLY\n'))
        self.assertNotIn('do-not-print', result.stdout + result.stderr)
        if status == 2:
            self.assertNotIn('stageSpaceReady=', result.stdout)
        return result.stdout

    def test_exact_boundary_and_non_kib_package(self):
        threshold = 58649 * 1024 - (4 << 20)
        self.assertIn('stageSpaceReady=true', self.check(0, str(threshold)))
        self.assertIn('stageSpaceReady=false', self.check(1, str(threshold + 1)))
        self.assertIn('minimumStageBytes=60057008 actualStageFreeBytes=60056576', self.check(1))
        self.put('df-report', DF.replace('58649', '58650'))
        self.assertIn('actualStageFreeBytes=60057600 stageSpaceReady=true', self.check(0))
        self.put('df-report', DF.replace('58649', '0'))
        self.assertIn('actualStageFreeBytes=0 stageSpaceReady=false', self.check(1))

    def test_wrong_target_or_fallback(self):
        for name, bad in [('sys/firmware/devicetree/base/compatible', 'cmcc,cmcc-s1i\0'),
                          ('proc/cmdline', 'root=ubi0:rootfs rdinit=/init'),
                          ('proc/cmdline', 'root=ubi0:rootfs root=/dev/ram0'),
                          ('proc/cmdline', 'other_root=ubi0:rootfs'),
                          ('sys/class/ubi/ubi1_0/name', 'rootfs'), ('sys/class/ubi/ubi1/ro_mode', '1'),
                          ('sys/class/ubi/ubi1/mtd_num', '../5'), ('sys/class/mtd/mtd6/name', 'system'),
                          ('sys/class/mtd/mtd6/size', '107'), ('sys/class/mtd/mtd6/offset', '0')]:
            with self.subTest(name=name, bad=bad):
                path = self.root / name
                original = path.read_bytes()
                self.put(name, bad)
                self.check(2)
                path.write_bytes(original)
        (self.root / 'run/cmcc-settings-ready').unlink()
        self.check(2)

    def test_unsafe_mount(self):
        for text in ('', MOUNT + '\n' + MOUNT, MOUNT.replace('rw,', 'ro,'), MOUNT.replace('ubifs', 'tmpfs'),
                     MOUNT.replace('noexec', 'exec'), MOUNT.replace('ubi1:data', 'ubi1:rootfs')):
            self.put('proc/mounts', text)
            self.check(2)

    def test_df_rejects_errors_and_inconsistent_input(self):
        for text in ('', DF + '\n' + DF, DF.replace('58649', '98305'), DF.replace('98304', '999999'),
                     DF.replace('58649', 'NA'), DF.replace('ubi1:data', 'tmpfs'), DF.replace('-data', '')):
            self.put('df-report', text)
            self.check(2)
        self.put('df-report', DF)
        self.put('df-error', '')
        self.check(2)

    def test_invalid_package_size(self):
        for size in ('', '-1', '0', '09', '1+1', 'do-not-print', '112197633', '123456789123456789'):
            self.check(2, size)


if __name__ == '__main__':
    unittest.main()
