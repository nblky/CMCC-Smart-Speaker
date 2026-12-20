# SPDX-License-Identifier: GPL-2.0-only
"""Host-side tests for the S1 sampler. No device access."""
import json
import unittest
from unittest.mock import Mock, patch

import measure


class SamplingTests(unittest.TestCase):
    def test_telemetry_is_fixed_and_limited(self):
        conn = Mock()
        response = conn.getresponse.return_value
        response.status = 200
        info = {'cpu': {'jiffies': [2, 0, 1, 5, 1, 0, 1]}, 'mem': {'total_kb': 200000, 'available_kb': 100000},
                'temps': [{'c': 31, 'name': 'ignored'}, {'c': 33}], 'net': {'extra': 'do not log'}}
        response.read.return_value = json.dumps(info).encode()
        row = measure.telemetry(conn)
        conn.request.assert_called_once_with('POST', '/api/telemetry', b'{}',
                                             {'Content-Type': 'application/json', 'X-CMCC-Request': '1'})
        self.assertEqual(row, {'availableKiB': 100000, 'totalKiB': 200000, 'ticks': info['cpu']['jiffies'],
                               'maxSensorC': 33})
        for response.status, response.read.return_value in [(302, b'{}'), (401, b'{}'), (200, b' ' * 65537)]:
            with self.assertRaises(ValueError):
                measure.telemetry(conn)

    def test_percent_weights_intervals_and_excludes_io_wait(self):
        times = [[0] * 7, [1, 0, 1, 5, 2, 1, 0], [4, 0, 3, 7, 4, 1, 1]]
        rows = [{'seconds': n, 'availableKiB': 30-n, 'totalKiB': 50, 'ticks': t, 'maxSensorC': None}
                for n, t in enumerate(times)]
        summary = measure.describe(rows)
        self.assertEqual(summary['cpuBusyPercent'], 45.0)
        self.assertEqual(summary['medianAvailableKiB'], 29)
        self.assertIsNone(summary['maxSensorC'])
        with self.assertRaises(ValueError):
            measure.busy(times[-1], times[0])
        rows[-1]['totalKiB'] += 1
        with self.assertRaises(ValueError):
            measure.describe(rows)

    def test_reboot_does_not_produce_a_baseline(self):
        with patch.object(measure, 'identity', side_effect=[({}, 600), ({}, 1)]), \
                patch.object(measure.http.client, 'HTTPConnection') as conn, \
                patch.object(measure.time, 'sleep'), patch.object(measure.time, 'monotonic', return_value=0), \
                patch.object(measure, 'telemetry', side_effect=[{'ticks': [0]*7}, {'ticks': [1]*7}]):
            with self.assertRaisesRegex(ValueError, 'rebooted'):
                measure.sample(1)
            conn.return_value.close.assert_called_once()


if __name__ == '__main__':
    unittest.main()
