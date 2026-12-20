# SPDX-License-Identifier: GPL-2.0-only
"""Exercise rejection of stale or internally inconsistent S1 evidence."""
import json
from pathlib import Path
import tempfile
import unittest

from acceptance import (KEY_PROBES, check_key_reader, check_assets, compare_kws, digest, guest, mixer_evidence, mute_evidence,
                        runtime_files, stream_evidence, usb_note, verify_inputs)
from audio_events import HEADER, check_api_history, check_replay, events
from check_release import evidence, verify_archive_files, verify_logs
from resources import mixer_samples, rust_sample


class AcceptanceTests(unittest.TestCase):
    def setUp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.out = Path(directory.name)
        self.candidate = {'version': 'dev', 'kernel': '7.3.10-cmcc-s1'}

    def test_key_claim_and_all_replay_checks_required_for_new_firmware(self):
        version = 'dev-s1rust.16'
        api = {'v1/device/capabilities': {'features': {'key_input': True}}}
        rows = ['S1-OS ' + s for s in KEY_PROBES]
        text = '\n'.join(rows)
        check_key_reader(text, 'trial', api, version)
        check_key_reader('', 'trial', {}, 'dev-s1rust.15')
        for row in rows:
            for broken in (text.replace(row, ''), text + '\n' + row):
                with self.assertRaises(ValueError):
                    check_key_reader(broken, 'trial', api, version)
        with self.assertRaises(ValueError):
            check_key_reader(text, 'nand', api, version)
        api['v1/device/capabilities']['features']['key_input'] = False
        check_key_reader('', 'ram', api, version)
        with self.assertRaises(ValueError):
            check_key_reader(text, 'trial', api, version)

    def test_runtime_manifest_needs_all_notices_and_matching_graphs(self):
        root = self.out / 'runtime'
        root.mkdir()
        installed = {}
        for name in ('LICENSE', 'ThirdPartyNotices.txt', 'libonnxruntime.so'):
            path = root / name
            path.write_text(name)
            target = '/usr/lib/' if name.endswith('.so') else '/usr/share/licenses/cmcc-kws/sherpa-ort-1.28.2-'
            installed[target + name] = digest(path)
        operators = root / 'operators.config'
        operators.write_text('# - /models/decoder.ort\n# - /models/encoder.int8.ort\n# - /models/joiner.int8.ort\n'
                             'ai.onnx;13;Abs\ncom.microsoft;1;DynamicQuantizeMatMul\n')
        files = list(root.iterdir())
        manifest = root / 'SHA256SUMS'

        def update():
            manifest.write_text(''.join(f'{digest(path)}  {path.name}\n' for path in files))

        update()
        self.assertEqual(runtime_files(self.out, installed)['operators.config'], digest(operators))
        with self.assertRaisesRegex(ValueError, 'installed runtime'):
            runtime_files(self.out, {**installed, '/usr/lib/libonnxruntime.so': 'a' * 64})
        manifest.write_text(manifest.read_text().splitlines()[0] + '\n')
        with self.assertRaisesRegex(ValueError, 'incomplete'):
            runtime_files(self.out, installed)
        operators.write_text(operators.read_text().replace('encoder', 'other'))
        update()
        with self.assertRaisesRegex(ValueError, 'operator list'):
            runtime_files(self.out, installed)
        operators.unlink()
        operators.symlink_to(root / 'LICENSE')
        with self.assertRaisesRegex(ValueError, 'invalid runtime file'):
            runtime_files(self.out, installed)

    def test_kws_same_total_different_sample_or_library_rejected(self):
        full, small = self.out / 'full', self.out / 'small'
        full.write_bytes(b'original')
        small.write_bytes(b'slim')
        pattern = '01' * 30
        log = (f'sherpa library sha256={digest(full)}\ncorpus sha256={"f" * 64}\n'
               '20/20 keyword offsets detected once each\n'
               f'clips pattern={pattern}\nclips: 30/60 positive trials, 0/52 negative triggers\n'
               f'holdout pattern={pattern}\nholdout: 30/60 positive trials, 0/60 negative triggers\n')
        candidate = log.replace(digest(full), digest(small))
        self.assertEqual(compare_kws(candidate, log, small, full)['candidateBytes'], 4)
        for bad in (log, candidate.replace(pattern, '10' * 30, 1), candidate.replace('0/52', '1/52'),
                    candidate.replace('f' * 64, 'd' * 64), candidate.replace('30/60', '29/60')):
            with self.assertRaises(ValueError):
                compare_kws(bad, log, small, full)
        with self.assertRaises(ValueError):
            compare_kws(log, log, full, full)

    def test_release_follows_successful_report_and_detects_changed_evidence(self):
        report = self.out / 'ACCEPTANCE.md'
        folder = self.out / 'evidence/20261219T230000Z'
        folder.mkdir(parents=True)
        (self.out / 'evidence/20261219T230001Z').mkdir()
        link = '[result](evidence/20261219T230000Z/results.json)'
        report.write_text(link)
        self.assertEqual(evidence(self.out), folder)
        report.write_text(link + link)
        with self.assertRaises(ValueError):
            evidence(self.out)
        hashes = {}
        for mode in ('images', 'trial-image', 'target', 'voice', 'ui', 'trial-224m', 'trial', 'ram', 'nand',
                     'recovery', 'install', 'recovery-old-package', 'install-old-package',
                     'recovery-old-recovery', 'install-old-recovery'):
            log = folder / (mode + '.log')
            log.write_text(mode)
            hashes[log.name] = digest(log)
        verify_logs(folder, hashes)
        with self.assertRaisesRegex(ValueError, 'invalid evidence'):
            verify_logs(folder, {**hashes, '../unexpected': '0' * 64})
        log.write_text('changed')
        with self.assertRaisesRegex(ValueError, 'changed evidence'):
            verify_logs(folder, hashes)

    def test_archive_uses_pinned_rust_and_ui(self):
        out = self.out / 'release'
        files = {'/usr/bin/cmcc-sserverd': out / 'cmcc-sserverd',
                 '/usr/bin/linux-voice-assistant-cpp': out / 'test/voice',
                 '/usr/bin/cmcc-kws': out / 'kws/usr/bin/cmcc-kws'}
        for name in ('index.html', 'style.css.gz', 'app.js.gz', 'speaker.svg'):
            files['/usr/share/cmcc-speaker-ui/' + name] = out / 'source/app/speaker-ui/dist' / name
        for path in files.values():
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text(path.name)
        installed = {name: digest(path) for name, path in files.items()}
        installed['/usr/bin/cmcc-web'] = 'f' * 64
        check_assets(out, installed, archive=True)
        for key in ('/usr/bin/cmcc-sserverd', '/usr/share/cmcc-speaker-ui/app.js.gz'):
            with self.assertRaisesRegex(ValueError, 'packaged file differs'):
                check_assets(out, {**installed, key: 'e' * 64}, archive=True)

        embedded = {k: v for k, v in installed.items() if '/cmcc-speaker-ui/' not in k}
        check_assets(out, embedded, archive=True, version='test-s1rust.18')
        with self.assertRaisesRegex(ValueError, 'asset list'):
            check_assets(out, installed, archive=True, version='test-s1rust.18')
        with self.assertRaisesRegex(ValueError, 'asset list'):
            check_assets(out, embedded, archive=True, version='test-s1rust.17')

    def test_archive_manifest_checks_own_sources_and_preview(self):
        source = self.out / 'source'
        source.mkdir()
        logs = self.out / 'logs'
        logs.mkdir()
        script = source / 'helper.py'
        script.write_text('helper')
        preview = self.out / 'preview.html'
        preview.write_text('preview')
        (source / 'link').symlink_to(preview)
        tools = logs / 'tools.sha256'
        row = f'{digest(script)}  helper.py\n'
        tools.write_text(row)
        (logs / 'preview.sha256').write_text(f'{digest(preview)}  preview.html\n')
        manifests = {'tools.sha256', 'preview.sha256'}
        self.assertEqual(verify_archive_files(self.out, logs, manifests), 2)
        for bad in ('', 'garbage', row + row, f'{digest(preview)}  link',
                    f'{digest(preview)}  ../preview.html', f'{digest(preview)}  {preview}',
                    f'{digest(preview)}  helper.py'):
            tools.write_text(bad)
            with self.assertRaises(ValueError):
                verify_archive_files(self.out, logs, manifests)
        tools.write_text(row)
        preview.write_text('changed')
        with self.assertRaisesRegex(ValueError, 'changed archive file'):
            verify_archive_files(self.out, logs, manifests)

    def test_guest_requires_correct_kernel_mode_and_unique_success(self):
        log = self.out / 'ram.log'
        good = f"Linux version {self.candidate['kernel']}-virt (build)\ncmcc_test=ram\nCMCC_S1_OS_OK\n"
        log.write_text(good)
        self.assertEqual(guest(log, 'ram', self.candidate), good)
        for bad in (good.replace('ram', 'trial'), good.replace('7.3.10', '7.3.8'), '',
                    good + 'CMCC_S1_OS_OK\n', good + 'Kernel panic', good + 'oom-kill:'):
            log.write_text(bad)
            with self.assertRaises(ValueError):
                guest(log, 'ram', self.candidate)

    def test_usb_cannot_reuse_same_version_with_new_package(self):
        path = self.out / 'usb.json'
        path.write_text(json.dumps({'model': 'CMCC-S1', 'candidateSha256': '1' * 64}))
        with self.assertRaisesRegex(ValueError, 'snapshot'):
            usb_note(path, self.candidate, '2' * 64, 4096)

    def test_rust_budget_and_per_level_samples(self):
        sample = 'S1-OS cmcc-sserverd Pss: 460 kB VmRSS:\t  464 kB RssAnon:\t 40 kB Threads:\t2 '
        self.assertEqual(rust_sample(sample)['pssKiB'], 460)
        for bad in (sample * 2, sample.replace('460', '465'), sample.replace('2 ', '3 '),
                    sample.replace('460', '2049').replace('464', '2200')):
            with self.assertRaises(ValueError):
                rust_sample(bad)
        times = 'S1-OS ALSA socket us: ' + ' '.join(map(str, range(101, 0, -1)))
        self.assertEqual(mixer_samples(times, 5151), {'p50Us': 51, 'p95Us': 96, 'maxUs': 101})
        for bad in (times + ' 2', times[:-2], times + '\n' + times, times.replace(' 10 ', ' 0 '),
                    times.replace(' 10 ', ' 11 ')):
            with self.assertRaises(ValueError):
                mixer_samples(bad, 5151)

    def test_mixer_requires_native_stereo_readback_and_faults(self):
        sweep = 'S1-OS ALSA stereo sweep: 101/101 levels, 18742 us total socket time\n'
        faults = 'S1-OS ALSA wrong card, missing and invalid controls, locks, same value and mic interlock OK\n'
        timeout = 'S1-OS expired volume and microphone commands discarded before ALSA write\n'
        good = sweep + faults + timeout
        self.assertEqual(mixer_evidence(good, 'trial'), 18742)
        self.assertEqual(mixer_evidence(sweep + faults, 'nand'), 18742)
        for bad in (sweep + faults, sweep + timeout, good + sweep, good.replace('101/', '100/'),
                    good.replace('18742', '0'), 'S1-OS HTTP PUT, same value, single failed write and mic interlock OK'):
            with self.assertRaises(ValueError):
                mixer_evidence(bad, 'trial')

    def test_private_logs_stay_out_of_audio_history(self):
        time = '2026-12-19T20:00:00.000Z '
        start = 'SSID do-not-export\n' + HEADER + '\n'
        gesture = time + 'key-115 held_ms=120 level=40->42\n'
        sample = start + time + 'voice=idle\n' + gesture + time + 'tr-volume level=42->33\n\nsecret'
        items = events(sample)
        self.assertEqual([item.get('source') for item in items], [None, 'key-115', 'tr-volume'])
        self.assertEqual(items[1]['heldMs'], 120)
        self.assertNotIn('secret', json.dumps(items))
        for bad in ('', sample * 2, start + 'secret', start + gesture * 33, start + gesture.replace('42', '120'),
                    start + gesture.replace(' held_ms=120', '')):
            with self.assertRaises(ValueError):
                events(bad)
        with self.assertRaisesRegex(ValueError, 'contact'):
            check_replay(sample)

    def test_transport_history_has_its_own_bound_and_fixed_labels(self):
        stamp = '2026-12-20T00:00:00.000Z '
        start = HEADER + '\n'
        step = stamp + 'local-voice level=33->42\n'
        sent = stamp + 'transport=key-164 source=dlna command=P result=sent\n'
        fallback = stamp + 'transport=local-voice result=unmatched\n'
        items = events(start + step * 32 + sent * 31 + fallback)
        self.assertEqual(len(items), 64)
        self.assertEqual(items[0]['source'], 'local-voice')
        self.assertEqual(items[-2]['receiver'], 'dlna')
        self.assertEqual(items[-1]['result'], 'unmatched')
        for bad in (sent * 33, sent + step, sent.replace('dlna', 'private-name'),
                    sent.replace('sent', 'sent private'), fallback.replace('local-voice', 'web')):
            with self.assertRaises(ValueError):
                events(start + bad)

    def test_web_history_matches_every_field_of_live_diagnostics(self):
        start = HEADER + '\n1970-01-01T00:00:01.123Z voice=idle\n1970-01-01T00:00:01.210Z '
        downloaded = start + 'key-114 held_ms=146 level=33->33 result=failed\n\n'
        api = 'S1-AUDIO-EVENTS {"truncated":false,"events":[{"phase":"idle","atMs":1123},' \
              '{"atMs":1210,"source":"key-114","before":33,"after":33,"heldMs":146,"failed":true}]}\n'
        check_api_history(downloaded + api)
        extra = '1970-01-01T00:00:01.500Z transport=local-voice result=timeout\n'
        check_api_history(downloaded[:-1] + extra + '\n' + api)
        for bad in ('', api + api, api.replace('true', '1'), api.replace('1123', '1122'),
                    api.replace('146', '147'), api.replace('false', 'true'), api.replace('idle', 'other'),
                    api.replace('"before":33', '"before":33,"private":"unexpected"')):
            with self.assertRaises(ValueError):
                check_api_history(downloaded + bad)

    def test_failed_audio_write_preserves_committed_level_and_source(self):
        start = HEADER + '\n2026-12-19T20:00:00.000Z '
        sample = start + 'sserverd level=24->24 result=failed\n'
        self.assertEqual(events(sample)[0], {'utc': '2026-12-19T20:00:00.000Z', 'source': 'sserverd',
                                             'before': 24, 'after': 24, 'result': 'failed'})
        for bad in (sample.replace('->24', '->90'), sample.replace('failed', 'ok'),
                    sample.replace('sserverd', 'unknown'), start + 'voice=idle result=failed'):
            with self.assertRaises(ValueError):
                events(bad)

    def test_mute_requires_complete_lifecycle_and_paired_memory_samples(self):
        cold = 'S1-OS muted boot skipped KWS model loading\n'
        sample = 'S1-OS KWS release: active=52000 muted=72000 KiB\n'
        resume = 'S1-OS KWS released twice on mute and resumed once per successful unmute\n'
        restart = 'S1-OS KWS child reaped and restarted once OK\n'
        ipc = 'S1-OS satellite mic datagram, Go gateway and Rust stereo readback OK\n'
        good = cold + sample + resume + ipc + restart
        self.assertEqual(mute_evidence(good, 'trial-224m')['deltaKiB'], 20000)
        self.assertEqual(mute_evidence(good[len(cold):], 'nand')['activeKiB'], 52000)
        for bad in (good[len(cold):], good + cold, good + sample, good.replace(resume, ''),
                    good.replace(restart, ''), good.replace(ipc, ''), cold + resume + sample + ipc + restart,
                    good.replace('72000', '42000'), good.replace('52000', '0'),
                    good.replace('72000', '229376'), good.replace('KiB', 'kB')):
            with self.subTest(bad=bad), self.assertRaises(ValueError):
                mute_evidence(bad, 'trial-224m')

    def test_stream_requires_final_checkpoint_and_bounded_memory(self):
        stats = {'VmHWM': 48000, 'VmRSS': 45000, 'RssAnon': 25000, 'Threads': 1}
        reset = f'64 alternating resets: warm={stats}, end={stats} (KiB, threads)\n'
        first = f'continuous audio=64.512s positives=1 {stats}\n'
        middle = f'continuous audio=604.160s positives=10 {stats}\n'
        end = f'continuous audio=664.160s positives=11 {dict(stats, RssAnon=27280)}\n'
        good = reset + first + middle + end
        self.assertEqual(stream_evidence(good, 11)['deltaAnonKiB'], 2280)
        self.assertEqual(stream_evidence(reset + first, 1)['positives'], 1)
        for bad in (good + 'Traceback', good + end, good.replace(reset, ''), good.replace(middle, ''),
                    good.replace(end, ''), good.replace('664.160', '650.000'), good.replace('27280', '29100'),
                    good.replace('48000', '66000'), good.replace("'Threads': 1", "'Threads': 2")):
            with self.subTest(bad=bad), self.assertRaises(ValueError):
                stream_evidence(bad, 11)

    def test_release_checks_payloads_and_all_three_manifests(self):
        files = {}
        for folder, names in [('images', ['boot.img', 'boot-ram.img', 'linux.dtb', 'system.ubi']),
                              ('trial/images', ['boot-ram.img']), ('upgrade', ['CMCC-S1-speaker-os-web-upgrade.tar.gz'])]:
            directory = self.out / folder
            directory.mkdir(parents=True)
            rows = []
            for name in names:
                files[f'{folder}/{name}'] = 'a' * 64
                rows.append(f'{"a" * 64}  {name}\n')
            (directory / 'SHA256SUMS').write_text(''.join(rows))
        for key, name in [('boot', 'upgrade/boot.img'), ('system', 'rootfs/rootfs.ubifs')]:
            path = self.out / name
            path.parent.mkdir(exist_ok=True)
            path.write_bytes(b'test')
            files[name] = 'b' * 64
            self.candidate[key] = {'bytes': 4, 'sha256': files[name]}
        for folder, suffix in [('kernel', ''), ('trial/kernel', '-trial'), ('virt', '-virt')]:
            directory = self.out / folder
            directory.mkdir()
            (directory / 'kernel.release').write_text(self.candidate['kernel'] + suffix)
        verify_inputs(self.out, self.candidate, files)
        for key in files:
            with self.subTest(key=key), self.assertRaises(ValueError):
                verify_inputs(self.out, self.candidate, {**files, key: 'c' * 64})
        (self.out / 'trial/kernel/kernel.release').write_text(self.candidate['kernel'])
        with self.assertRaisesRegex(ValueError, 'release mismatch'):
            verify_inputs(self.out, self.candidate, files)


if __name__ == '__main__':
    unittest.main()
