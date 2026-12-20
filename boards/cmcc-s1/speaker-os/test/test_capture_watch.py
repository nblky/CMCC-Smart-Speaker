# SPDX-License-Identifier: GPL-2.0-only
"""Trial capture counter checks. No device, playback or microphone access."""
from copy import deepcopy
import json
import unittest
from unittest.mock import patch

import capture_watch as watch
import capture_baseline as baseline


def fixtures():
    ident = dict(model='CMCC-S1', api_version=1)
    detector = dict(hits=0, confirmedFrames=0, sendErrors=0)
    return {
        'v1/health': dict(**ident, version='1', service='cmcc-sserverd'),
        'v1/device/capabilities': dict(**ident, hardware=dict(microphones=4, led_count=12,
                                                            capture_rate_hz=16000, playback_rate_hz=48000)),
        'v1/audio': dict(mediaMuted=True, micMuted=False, percent=8, level=0, step=1),
        'v1/audio/events': dict(events=[], truncated=False),
        'session': dict(listen='usb'), 'sound-settings': dict(operation=False, wake=False, startup=False),
        'firmware-status': dict(kernel='Linux test', upgrade=dict(installedVersion='trial')),
        'v1/device/runtime': dict(kernel='test', firmware='trial', version='1', totalKiB=200000,
                                  availableKiB=61000, kwsAnonKiB=19200, voicePhase='idle'),
        'integrations': dict(esphome=False, esphomeEnabled=False, sendspin=False, sendspinEnabled=False),
        'voice': dict(wakeAvailable=True, wakeWord='和苗和苗', phase='idle', arrayReady=True,
                      microphoneDbfs=[-80] * 4, private='do-not-store', wakeMeter=dict(
                          captureGaps=0, processingErrors=0, droppedFrames=0,
                          capture=dict(periods=100, xruns=0, overBudget=0, partialReads=0, interrupts=0, maxUs=110),
                          detectors=[detector.copy() for _ in range(5)])),
    }


def sequence(confirmed=True):
    rows = []
    for i in range(9):
        snapshot = fixtures()
        meter = snapshot['voice']['wakeMeter']
        meter['capture'].update(periods=100*(i+1), overBudget=i, maxUs=10001 + i)
        meter['detectors'][0]['confirmedFrames'] = 64 * i if confirmed else 0
        meter['droppedFrames'] = 2 if i == 3 else 0
        rows.append(snapshot)
    return rows


def guest(rows):
    lines = ['S1-MIC-API open ' + path + ' ' + json.dumps(value) for path, value in fixtures().items()]
    for i, row in enumerate(rows):
        lines += [f'S1-WATCH {i} {path} {json.dumps(row[path])}' for path in watch.PATHS]
    return '\n'.join(lines)


class CaptureTests(unittest.TestCase):
    def test_baseline_accepts_directional_detectors_and_omits_levels(self):
        states = sequence()
        for item in states:
            voice = item['voice']
            voice.update(arrayReady=True, phase='idle', microphoneDbfs=[-41.123] * 4, echoCancellation=False)
            meter = voice['wakeMeter']
            meter.update(echoActive=True, referenceActive=False, spatialWake=True)
            meter['capture']['meanUs'] = 2400
            meter['detectors'][1].update(meter['detectors'][0])
        state = dict(model='CMCC-S1', usbIP='192.168.78.1', version='dev', kernel='Linux 7.3.8')
        api = {'security': dict(usb=True), 'state': state,
               'firmware-status': dict(bootMode='nand', kernel=state['kernel'], upgrade=dict(installedVersion='dev'))}
        frames = iter(states)

        def get(key):
            return next(frames)['voice'] if key == 'voice' else api[key]

        with patch.object(baseline.time, 'sleep'):
            summary = baseline.observe(8, get)
        self.assertEqual(summary['otherDetectors'][0]['confirmedFrames'], 512)
        self.assertEqual(summary['activeSampleCounts']['echoCancellation'], 0)
        self.assertNotIn('41.123', json.dumps(summary))
        voice['echoCancellation'] = True
        with self.assertRaises(ValueError):
            baseline.sample(voice)
        api['security']['usb'] = False
        with self.assertRaises(ValueError):
            baseline.identity(api.__getitem__)

    def test_window_reset_is_not_a_cumulative_error_delta(self):
        report = watch.guest_watch(guest(sequence()))
        self.assertEqual(report['delta']['periods'], 800)
        self.assertEqual(report['delta']['confirmedFrames'], 512)
        self.assertEqual(report['delta']['overBudget'], 8)
        self.assertEqual(report['sampledWindowMax'], dict(processingErrors=0, droppedFrames=2, maxUs=10009))
        self.assertNotIn('do-not-store', json.dumps(report))
        self.assertNotIn('microphoneDbfs', json.dumps(report))

    def test_idle_detector_missing_packet_and_unexpected_wake(self):
        for rows in (sequence(False), sequence()[:-1]):
            with self.assertRaises(ValueError):
                watch.guest_watch(guest(rows))
        rows = sequence()
        rows[-1]['voice']['wakeMeter']['detectors'][0]['hits'] = 1
        with self.assertRaises(ValueError):
            watch.guest_watch(guest(rows))

    def test_reject_stalled_reset_or_invalid_counts(self):
        for k, value in [('periods', 400), ('periods', 499), ('overBudget', 1), ('xruns', True),
                         ('interrupts', -1), ('partialReads', 1 << 32)]:
            rows = sequence()
            rows[4]['voice']['wakeMeter']['capture'][k] = value
            with self.subTest(field=k), self.assertRaises(ValueError):
                watch.guest_watch(guest(rows))
        for i, value in [(0, 63), (0, 64), (1, 64)]:
            rows = sequence()
            rows[4]['voice']['wakeMeter']['detectors'][i]['confirmedFrames'] = value
            with self.subTest(slot=i), self.assertRaises(ValueError):
                watch.guest_watch(guest(rows))

    def test_privacy_guards_and_firmware_identity(self):
        initial = fixtures()
        for path, updates in [('v1/audio', dict(micMuted=True)), ('v1/audio', dict(mediaMuted=False, level=8)),
                              ('integrations', dict(sendspin=True, sendspinEnabled=True)),
                              ('v1/device/runtime', dict(firmware='changed')), ('voice', dict(arrayReady=False))]:
            sample = deepcopy(initial)
            sample[path].update(updates)
            with self.subTest(path=path), self.assertRaises(ValueError):
                watch.reading(sample, initial)

    def test_device_rejected_before_sampling(self):
        with patch.object(watch, 'inspect', side_effect=ValueError('wrong device')), patch.object(watch, 'read_status') as get:
            with self.assertRaisesRegex(ValueError, 'wrong device'):
                watch.observe(None, 5)
            get.assert_not_called()


if __name__ == '__main__':
    unittest.main()
