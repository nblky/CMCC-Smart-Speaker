# SPDX-License-Identifier: GPL-2.0-only
"""Run USB preflight, trial and installed checks without opening a network connection."""
import hashlib
import io
import json
from pathlib import Path
import tarfile
import tempfile
import unittest
from unittest.mock import patch

import usb


class USBChecks(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.package = Path(temp.name) / 'test.tar.gz'
        self.write_manifest()
        # Any accidental use of the real transport is a test failure.
        connection = patch.object(usb.http.client, 'HTTPConnection', side_effect=AssertionError('network access'))
        self.transport = connection.start()
        self.addCleanup(connection.stop)

    def write_manifest(self, **overrides):
        manifest = {'format': 'cmcc-s1-sysupgrade-v3', 'model': 'CMCC-S1', 'kernel': '7.3.10-cmcc-s1',
                    'version': 'candidate', **overrides}
        data = json.dumps(manifest).encode()
        with tarfile.open(self.package, 'w:gz') as package:
            member = tarfile.TarInfo('manifest.json')
            member.size = len(data)
            package.addfile(member, io.BytesIO(data))

    def inspect(self, mode, **changes):
        trial = mode in ('trial', 'open', 'closed')
        version = 'old' if mode == 'preflight' else 'candidate'
        kernel = 'Linux 7.3.8' if mode == 'preflight' else 'Linux 7.3.10-cmcc-s1' + ('-trial' if trial else '')
        parts = {} if trial else {'boot': 15 << 20, 'system': 98 << 20, 'data': 107 << 20}
        responses = {
            'state': {'model': 'CMCC-S1', 'version': version, 'kernel': kernel, 'usbIP': usb.USB_ADDRESS,
                      'settingsPersistent': not trial, 'ssid': 'do-not-record'},
            'firmware-status': {'bootMode': 'ram' if trial else 'nand', 'settingsPersistent': not trial,
                                'partitions': parts, 'kernel': kernel,
                                'upgrade': {'installReady': not trial, 'recoveryRequired': False, 'installedVersion': version}},
            'v1/health': {'service': 'cmcc-sserverd', 'version': '0.1.2', 'model': 'CMCC-S1', 'api_version': 1},
            'v1/device/runtime': {'version': '0.1.2', 'kernel': kernel.split()[1], 'firmware': version,
                                  'voicePhase': 'muted' if trial else 'idle', 'availableKiB': 64000,
                                  'totalKiB': 221000, 'kwsAnonKiB': None if trial else 24480},
            'v1/device/capabilities': {'model': 'CMCC-S1', 'api_version': 1, 'features': {'key_input': True}, 'hardware': {
                'microphones': 4, 'led_count': 12, 'capture_rate_hz': 16000, 'playback_rate_hz': 48000}},
            'v1/audio': {'level': 0 if trial else 8, 'percent': 8, 'step': 1, 'mediaMuted': trial, 'micMuted': trial},
            'v1/audio/events': {'truncated': False, 'events': [{'atMs': 1234, 'phase': 'offline'}]},
            'session': {'listen': 'usb', 'auth': 'off', 'other': 'do-not-record'},
            'sound-settings': {'startup': False, 'wake': False, 'operation': False},
            'voice': {'wakeAvailable': True, 'wakeWord': '和苗和苗', 'arrayReady': not trial,
                      'phase': 'muted' if trial else 'idle', 'microphoneDbfs': None if trial else [-67] * 4},
            'integrations': {'esphome': not trial, 'esphomeEnabled': not trial, 'sendspin': False, 'sendspinEnabled': False},
        }
        if mode in ('open', 'closed'):
            responses['v1/audio/events']['events'].append({'atMs': 1235, 'phase': 'listening'})
        if mode == 'open':
            responses['v1/audio']['micMuted'] = False
            responses['v1/device/runtime'].update(voicePhase='idle', kwsAnonKiB=19000)
            responses['voice'].update(phase='idle', arrayReady=True, microphoneDbfs=[-90, -50, -100, -21],
                                      wakeMeter={'capture': {'periods': 50, 'overBudget': 1, 'xruns': 0},
                                                 'captureGaps': 0, 'processingErrors': 0, 'droppedFrames': 2})
        for path, value in changes.items():
            current = responses
            *keys, last = path.split('.')
            for key in keys:
                current = current[key]
            current[last] = value
        if mode == 'preflight':
            responses = {key: responses[key] for key in ('state', 'firmware-status', 'session')}
        return usb.inspect(self.package, mode == 'installed', mode == 'trial', responses.__getitem__,
                           trial_mic=mode if mode in ('open', 'closed') else None)

    def test_configured_phrases_require_live_ack(self):
        custom = {'voice.wakeWords': [{'label': '星河听听'}], 'voice.wakeWord': '星河听听'}
        with self.assertRaisesRegex(ValueError, 'not loaded'):
            self.inspect('installed', **custom)
        custom['voice.wakeApplied'] = True
        self.assertEqual(self.inspect('installed', **custom)['voicePhase'], 'idle')

    def test_trial_mic_checks_do_not_publish_levels_or_accept_media_activity(self):
        opened = self.inspect('open')
        self.assertEqual(opened['capture']['droppedFrames'], 2)
        self.assertEqual(opened['kwsAnonKiB'], 19000)
        self.assertNotIn('microphoneDbfs', opened)
        self.assertNotIn('atMs', json.dumps(opened))
        closed = self.inspect('closed')
        self.assertNotIn('capture', closed)
        self.assertIsNone(closed['kwsAnonKiB'])
        for mode in ('open', 'closed'):
            for changes in ({'v1/audio.micPending': True}, {'v1/audio/events.events': [{'source': 'key-115'}]},
                            {'v1/audio.mediaMuted': False, 'v1/audio.level': 8},
                            {'firmware-status.partitions': {'boot': 1}}, {'session.listen': 'any'}):
                with self.subTest(mode=mode, changes=changes), self.assertRaises(ValueError):
                    self.inspect(mode, **changes)
        for bad in (False, float('nan'), -101, 1, None):
            with self.assertRaises(ValueError):
                self.inspect('open', **{'voice.microphoneDbfs': [-10, -20, -30, bad]})
        for path, value in [('voice.wakeMeter.capture.periods', 0), ('voice.wakeMeter.droppedFrames', False),
                            ('v1/device/runtime.kwsAnonKiB', None), ('voice.wakeMeter', None)]:
            with self.assertRaises(ValueError):
                self.inspect('open', **{path: value})
        for path, value in [('voice.wakeMeter', {}), ('v1/device/runtime.kwsAnonKiB', 19000)]:
            with self.assertRaises(ValueError):
                self.inspect('closed', **{path: value})

    def test_trial_rejects_listeners_even_if_they_match_settings(self):
        for key in ('esphome', 'sendspin'):
            enabled = {f'integrations.{key}': True, f'integrations.{key}Enabled': True}
            self.inspect('installed', **enabled)
            for mode in ('trial', 'open', 'closed'):
                with self.subTest(key=key, mode=mode), self.assertRaisesRegex(ValueError, key + ' listener enabled'):
                    self.inspect(mode, **enabled)

    def test_deployed_candidate_requires_a_live_key_reader(self):
        for mode in ('trial', 'installed', 'open', 'closed'):
            for features in ({}, {'key_input': False}, {'key_input': 1}):
                with self.subTest(mode=mode, features=features), self.assertRaisesRegex(ValueError, 'S1 ADC'):
                    self.inspect(mode, **{'v1/device/capabilities.features': features})

    def test_stages(self):
        result = self.inspect('preflight')
        self.assertEqual(result['installed'], 'old')
        self.assertEqual(result['minimumStageBytes'], self.package.stat().st_size + (4 << 20))
        self.assertIsNone(result['actualStageFreeBytes'])
        self.assertIsNone(result['stageSpaceReady'])
        self.assertEqual(result['candidateSha256'], hashlib.sha256(self.package.read_bytes()).hexdigest())
        self.assertEqual((result['webAuth'], result['webListen']), ('off', 'usb'))
        self.assertNotIn('do-not-record', json.dumps(result))
        self.assertEqual(self.inspect('installed')['voicePhase'], 'idle')
        trial = self.inspect('trial')
        self.assertEqual(trial['voicePhase'], 'muted')
        self.assertNotIn('minimumStageBytes', trial)
        self.assertNotIn('atMs', json.dumps(trial))

    def test_untouched_trial_rejects_activity_even_when_currently_muted(self):
        self.inspect('trial', **{'v1/audio/events.events': []})
        for trace in ([{'atMs': 1, 'source': 'sserverd', 'before': 0, 'after': 33, 'failed': False},
                       {'atMs': 2, 'source': 'tr-volume', 'before': 33, 'after': 0, 'failed': False}],
                      [{'atMs': 3, 'phase': 'listening'}], [{'phase': 'idle', 'atMs': False}],
                      [{'atMs': 4, 'phase': 'idle'}] * 33, [None], None):
            with self.assertRaises(ValueError):
                self.inspect('trial', **{'v1/audio/events.events': trace})
        with self.assertRaises(ValueError):
            self.inspect('trial', **{'v1/audio/events.truncated': True})

    def test_data_space_snapshot(self):
        minimum = self.package.stat().st_size + (4 << 20)
        for amount, expected in [(0, False), (minimum - 1, False), (minimum, True), (minimum + 1, True)]:
            result = self.inspect('preflight', **{'firmware-status.upgrade.stageFreeBytes': amount})
            self.assertIs(result['stageSpaceReady'], expected)
        for amount in (-1, True, 108 << 20):
            with self.assertRaises(ValueError):
                self.inspect('installed', **{'firmware-status.upgrade.stageFreeBytes': amount})

    def test_reject_wrong_image(self):
        for field in ('model', 'kernel', 'format'):
            self.write_manifest(**{field: 'other'})
            with self.subTest(field=field), self.assertRaises(ValueError):
                self.inspect('preflight')

    def test_reject_bad_device_or_service(self):
        for mode, failures in {
            'preflight': {'state.model': 'CMCC-SL1', 'state.usbIP': '', 'firmware-status.bootMode': 'ram',
                          'firmware-status.partitions.system': 1, 'firmware-status.settingsPersistent': False,
                          'firmware-status.upgrade.recoveryRequired': True, 'firmware-status.upgrade.installReady': False,
                          'state.kernel': 'Linux 0', 'state.version': 'other',
                          'session.listen': 'unexpected', 'session.auth': 'do-not-record'},
            'installed': {'v1/health.api_version': True, 'v1/device/capabilities.hardware.microphones': 2,
                          'v1/device/runtime.kwsAnonKiB': None, 'v1/device/runtime.availableKiB': 250000,
                          'v1/device/runtime.kernel': 'other', 'v1/device/runtime.version': 'old',
                          'v1/audio.level': 101, 'v1/audio.step': 2, 'v1/audio.micMuted': 0, 'voice.arrayReady': False,
                          'voice.microphoneDbfs': [-40], 'voice.phase': 'error', 'voice.wakeAvailable': False,
                          'integrations.esphome': False, 'integrations.sendspin': True},
            'trial': {'firmware-status.partitions': {'boot': 1}, 'firmware-status.upgrade.installReady': True,
                      'v1/device/runtime.kwsAnonKiB': 20480, 'v1/device/runtime.voicePhase': 'idle',
                      'v1/audio.micMuted': False, 'v1/audio.mediaMuted': False, 'v1/audio.percent': 9,
                      'v1/audio.level': False, 'voice.phase': 'idle', 'voice.microphoneDbfs': [-40] * 4,
                      'session.listen': 'all', 'sound-settings.operation': True, 'sound-settings.wake': True,
                      'sound-settings.startup': True},
        }.items():
            for path, value in failures.items():
                with self.subTest(mode=mode, path=path), self.assertRaises(ValueError):
                    self.inspect(mode, **{path: value})
        for field, value in [('version', 'other'), ('kernel', '7.3.9-cmcc-s1')]:
            self.write_manifest(**{field: value})
            with self.subTest(field=field), self.assertRaisesRegex(ValueError, 'candidate is not running'):
                self.inspect('installed')

    def test_transport_only_get_no_redirects(self):
        self.transport.side_effect = None
        connection = self.transport.return_value
        response = connection.getresponse.return_value
        for code, body in [(302, b'{}'), (401, b'{}'), (200, b'[]'), (200, b'{}' + b' ' * (512 * 1024))]:
            response.status, response.read.return_value = code, body
            with self.subTest(code=code), self.assertRaises(ValueError):
                usb.read_status('state')
            connection.request.assert_called_once_with('GET', '/api/state', headers={'Accept': 'application/json'})
            connection.close.assert_called_once()
            connection.reset_mock()


if __name__ == '__main__':
    unittest.main()
