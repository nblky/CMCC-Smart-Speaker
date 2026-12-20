# SPDX-License-Identifier: GPL-2.0-only
"""Replay synthetic host + guest evidence without QEMU, a device or protocol dependencies."""
import hashlib
import json
from pathlib import Path
import tempfile
import unittest

import peer


class PeerTest(unittest.TestCase):
    def setUp(self):
        folder = tempfile.TemporaryDirectory()
        self.addCleanup(folder.cleanup)
        self.logs = Path(folder.name)
        self.record = {'candidate': {'version': 'test', 'kernel': '7.3.10-cmcc-s1'}, 'rust': '0.1.5',
                       'installed': {path: c * 64 for path, c in zip(peer.PROGRAMS, 'abc')}}
        for name in peer.PROTOCOLS:
            self.write(name)

    def write(self, name):
        kernel = self.record['candidate']['kernel'] + '-virt'
        info = dict(model='CMCC-S1', api_version=1)
        snapshot = {
            'v1/health': dict(**info, service='cmcc-sserverd', version='0.1.5'),
            'v1/device/capabilities': dict(**info, hardware=dict(microphones=4, led_count=12,
                                                                capture_rate_hz=16000, playback_rate_hz=48000)),
            'v1/device/runtime': dict(version='0.1.5', kernel=kernel, firmware='test', availableKiB=51200,
                                      totalKiB=214000, kwsAnonKiB=None, voicePhase='muted'),
            'v1/audio': dict(level=0, mediaMuted=True, micMuted=True, percent=8, step=1),
            'v1/audio/events': dict(events=[dict(phase='idle', atMs=1)], truncated=False),
            'session': dict(listen='usb'), 'sound-settings': dict(startup=False, wake=False, operation=False),
            'voice': dict(wakeAvailable=True, wakeWord='和苗和苗', phase='muted', microphoneDbfs=None),
            'integrations': dict(esphome=False, esphomeEnabled=False, sendspin=False, sendspinEnabled=False),
            'firmware-status': dict(bootMode='ram', partitions={}, kernel='Linux ' + kernel, settingsPersistent=False,
                                    upgrade=dict(installReady=False, installedVersion='test')),
        }
        lines = [f'Linux version {kernel} #1', f'Kernel command line: cmcc_test=trial cmcc_peer={name}',
                 'Memory: 174000K/229376K available']
        lines += [f'S1-GUEST-API {k} {json.dumps(v)}' for k, v in snapshot.items()]
        lines += [f'{sha}  {path}' for path, sha in self.record['installed'].items()]
        levels = [0, 33, 27, 0, 27, 53, 53, 41, 33]
        history = snapshot['v1/audio/events']
        for n, (before, after) in enumerate(zip(levels, levels[1:])):
            history['events'].append(dict(atMs=n + 2, before=before, after=after, failed=n == 5,
                                          source='tr-volume' if n in (0, 7) else name))
        lines += ['S1-PEER ' + step for step in ('ready', 'connected', 'stereo 27', 'stereo 0', 'stereo 27',
                                                'stereo 53', 'locked', 'rejected', 'stereo 41', 'local 33',
                                                'events ' + json.dumps(history), name + ' complete')]
        raw = ('\r\n'.join(lines + ['CMCC_S1_OS_OK', ''])).encode()
        (self.logs / f'peer-{name}.log').write_bytes(raw)
        esp = name == 'esphome'
        host = dict(protocol=name, library='aioesphomeapi' if esp else 'aiosendspin', version='46.35.1' if esp else '14.0.0',
                    profile='2026.12.1 API 1.20 / 36 entities' if esp else 'player@v1', firmware='test', rejected=91,
                    guestSha256=hashlib.sha256(raw).hexdigest(), feedback=[[v, i == 2] for i, v in enumerate(
                        [33, 27, 0 if esp else 27, 27, 53, 53, 41, 33])])
        (self.logs / f'run-peer-{name}.log').write_text('PASS S1-PEER ' + json.dumps(host) + '\n')

    def test_valid_pair_and_partial_runs(self):
        reports = peer.summarize(self.logs, self.record)
        self.assertEqual(set(reports), {'esphome', 'sendspin'})
        for name in peer.LOGS:
            path = self.logs / name
            raw = path.read_bytes()
            path.unlink()
            with self.assertRaises(FileNotFoundError):
                peer.summarize(self.logs, self.record)
            path.write_bytes(raw)

    def test_guest_identity_and_quiet_start(self):
        text = (self.logs / 'peer-esphome.log').read_text()
        for a, b in [('229376K', '262144K'), ('cmcc_test=trial', 'cmcc_test=ram'), ('cmcc_peer=esphome', 'cmcc_peer=sendspin'),
                     ('7.3.10', '7.3.8'), ('0.1.5', '0.1.4'), ('"test"', '"prior"'), ('"usb"', '"any"'),
                     ('"esphome": false', '"esphome": true'), ('"micMuted": true', '"micMuted": false'),
                     ('"bootMode": "ram"', '"bootMode": "nand"'), ('CMCC_S1_OS_OK', 'Kernel panic'),
                     *( (c * 64, 'd' * 64) for c in 'abc')]:
            with self.subTest(original=a), self.assertRaises(ValueError):
                peer.evidence(text.replace(a, b), 'esphome', self.record)

    def test_reject_wrong_source_extra_event_and_corrupt_trace(self):
        text = (self.logs / 'peer-sendspin.log').read_text()
        for a, b in [('"source": "sendspin"', '"source": "tr-volume"'), ('"failed": true', '"failed": 1'),
                     ('"after": 53', '"after": 91'), ('"atMs": 7', '"atMs": 1'), ('"truncated": false', '"truncated": true'),
                     ('S1-PEER locked', 'S1-PEER rejected'), ('S1-PEER local 33', ''), ('S1-PEER stereo 41', ''),
                     ('S1-PEER events {', 'S1-PEER events {bad'), ('"atMs": 3', '"phase": "idle", "atMs": 3'),
                     ('"atMs": 9', '"atMs": 9}, {"phase": "idle", "atMs": 10')]:
            with self.subTest(original=a), self.assertRaises(ValueError):
                peer.evidence(text.replace(a, b), 'sendspin', self.record)

    def test_bind_client_feedback_to_one_guest(self):
        path = self.logs / 'run-peer-esphome.log'
        text = path.read_text()
        for a, b in [('PASS', 'FAIL'), ('46.35.1', '46.35.2'), ('2026.12.1', '2026.12.2'), ('36 entities', '35 entities'),
                     ('[0, true]', '[27, true]'), ('[53, false], [53, false]', '[53, false], [91, false]'),
                     (', [33, false]', ''), ('"rejected": 91', '"rejected": 90'), ('"esphome"', '"sendspin"')]:
            path.write_text(text.replace(a, b))
            with self.subTest(original=a), self.assertRaises(ValueError):
                peer.summarize(self.logs, self.record)
        path.write_text(text + text)
        with self.assertRaises(ValueError):
            peer.summarize(self.logs, self.record)
        path.write_text(text)
        with (self.logs / 'peer-esphome.log').open('a') as log:
            log.write('stale copy\n')
        with self.assertRaises(ValueError):
            peer.summarize(self.logs, self.record)


if __name__ == '__main__':
    unittest.main()
