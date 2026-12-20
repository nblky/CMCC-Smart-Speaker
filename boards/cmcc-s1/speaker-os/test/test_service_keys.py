# SPDX-License-Identifier: GPL-2.0-only
import unittest

from service_trial import key_transitions


class KeyTransitionTests(unittest.TestCase):
    def test_order_pid_program_and_gain(self):
        slots = ['embedded', 'a', 'a', 'b', 'b', 'a', 'embedded']
        lines = []
        for index, slot in enumerate(slots):
            path = '/usr/bin' if slot == 'embedded' else f'/run/cmcc-service/{slot}'
            lines.append(f'S1-CHECK-KEYS gateway=99 rust={100 + index} exe={path}/cmcc-sserverd levels=33,42,33')
        text = '\n'.join(lines)
        self.assertEqual(key_transitions(text), slots)
        for bad in (text + '\nstat: not found', text.replace(lines[0], ''), text + '\n' + lines[-1],
                    text.replace('99', '111', 1), text.replace('rust=102', 'rust=101'),
                    text.replace('/a/', '/b/', 1), text.replace('42,33', '42,42', 1)):
            with self.assertRaises(ValueError):
                key_transitions(bad)


if __name__ == '__main__':
    unittest.main()
