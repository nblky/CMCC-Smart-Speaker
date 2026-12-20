# SPDX-License-Identifier: GPL-2.0-only
import unittest

from service_cold import checkpoint, PHASES


def complete(phase):
    slot = PHASES[phase]
    selected = ('S1 accepted service sequence=2\nS1 accepted service sequence=3' if phase == 'initial'
                else 'S1 selected service ' + slot)
    io = '856+0 records in\n856+0 records out\n' * (1 if phase == 'initial' else 2)
    return ('cmcc_test=service-cold snd_dummy.id=CMCCS1\nK/229376K available\n'
            'S1-OS verified 256 MiB disposable NAND\n' + io + selected + '\n'
            f'S1 cold phase={phase} slot={slot} floor=3 volume=33\nS1_COLD_OK\n')


class ColdBoot(unittest.TestCase):
    def test_boot_and_restore(self):
        for phase in PHASES:
            checkpoint(complete(phase), phase)

    def test_reject_memory_and_disk_warnings(self):
        for warning in ('page allocation failure:', 'oom-kill:', 'Call trace:', 'I/O error', 'UBIFS error:'):
            with self.subTest(warning=warning), self.assertRaises(ValueError):
                checkpoint(complete('latest') + warning, 'latest')

    def test_reject_bad_transfer_or_selection(self):
        for old, new in (('856+0', '855+0'), ('volume=33', 'volume=100'), ('service a', 'service b'),
                         ('floor=3', 'floor=2'), ('S1_COLD_OK', ''), ('S1_COLD_OK', 'S1 accepted service sequence=4\nS1_COLD_OK')):
            with self.subTest(old=old), self.assertRaises(ValueError):
                checkpoint(complete('rollback').replace(old, new), 'rollback')
