#!/usr/bin/env python3
# SPDX-License-Identifier: GPL-2.0-only
"""Exercise an already built S1 release and bind the results to its actual bytes."""
import argparse
from datetime import datetime, timezone
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tarfile

from usb import check
from acceptance_report import render
from audio_events import check_api_history, check_replay
from measure import describe
from resources import resources, rust_binary
from mixer_bench import measurements
from web_bench import web_measurements
from kws_background import compare as compare_background, compare_graphs, compare_runtime, matched_detector
from verify import mic_stages
from capture_watch import guest_watch
import peer
import kernel_pair
import nand_health
import ram_pair
import service_cold
import service_trial

HERE = Path(__file__).resolve().parent
PACKAGE = 'upgrade/CMCC-S1-speaker-os-web-upgrade.tar.gz'
TRIAL = 'trial/images/boot-ram.img'
IMAGES = (TRIAL, PACKAGE, 'images/boot-ram.img', 'images/boot.img', 'images/system.ubi',
          'rootfs/rootfs.ubifs', 'upgrade/boot.img', 'upgrade/recovery.img', 'images/linux.dtb')
BOOTS = ('trial', 'ram', 'nand')
VARIANTS = ('', '-old-recovery', '-old-package')
PROCESSES = ('cmcc-sserverd', 'cmcc-web', 'linux-voice-ass', 'pulseaudio', 'cmcc-kws')
UI = Path('app/speaker-ui/dist')


def digest(path):
    result = hashlib.sha256()
    with path.open('rb') as stream:
        for chunk in iter(lambda: stream.read(1 << 20), b''):
            result.update(chunk)
    return result.hexdigest()


def manifest(path):
    with tarfile.open(path, 'r|gz') as package:
        entry = package.next()
        check(entry and entry.isfile() and entry.name == 'manifest.json' and entry.size <= 4096, 'bad manifest')
        data = json.load(package.extractfile(entry))
    check(data['model'] == 'CMCC-S1' and data['format'] == 'cmcc-s1-sysupgrade-v3', 'wrong board or format')
    return data


def verify_inputs(out, package, files):
    for folder, names in [('images', ['boot.img', 'boot-ram.img', 'linux.dtb', 'system.ubi']),
                          ('trial/images', ['boot-ram.img']), ('upgrade', [Path(PACKAGE).name])]:
        expected = [f'{files[folder + "/" + name]}  {name}' for name in names]
        check(sorted((out / folder / 'SHA256SUMS').read_text().splitlines()) == sorted(expected),
              f'{folder}/SHA256SUMS does not match the release')
    for key, name in [('boot', 'upgrade/boot.img'), ('system', 'rootfs/rootfs.ubifs')]:
        check(package[key] == {'bytes': (out / name).stat().st_size, 'sha256': files[name]}, f'{key} mismatch')
    for directory, suffix in [('kernel', ''), ('trial/kernel', '-trial'), ('virt', '-virt')]:
        check((out / directory / 'kernel.release').read_text().strip() == package['kernel'] + suffix,
              f'{directory} release mismatch')


def guest(log, mode, package):
    text = log.read_text(errors='replace')
    check(text.splitlines().count('CMCC_S1_OS_OK') == 1 and 'oom-kill:' not in text and 'Kernel panic' not in text,
          f'incomplete guest test: {log}')
    check(f'cmcc_test={mode}' in text and f"Linux version {package['kernel']}-virt " in text, f'wrong guest: {log}')
    return text


def mic_evidence(logs, record, *, watch=False):
    text = guest(logs / ('trial-watch.log' if watch else 'trial-mic.log'), 'trial', record['candidate'])
    check('cmcc_mic_probe=1' in text and 'K/229376K available' in text, 'wrong microphone trial')
    for row in ('S1-GUEST-API', 'S1-MIC-API open', 'S1-MIC-API closed'):
        runtime, = re.findall(rf'^{row} v1/device/runtime (.+)$', text, re.M)
        data = json.loads(runtime)
        check(data['firmware'] == record['candidate']['version'] and data['version'] == record['rust'] and
              data['kernel'] == record['candidate']['kernel'] + '-virt', 'wrong trial mic firmware')
    stages = mic_stages(text)
    if watch:
        hashes = re.findall(r'^([a-f0-9]{64})  (/usr/\S+)$', text, re.M)
        binaries = ('/usr/bin/linux-voice-assistant-cpp', '/usr/bin/cmcc-kws')
        check('cmcc_watch=1' in text and hashes == [(record['installed'][name], name) for name in binaries],
              'wrong capture watch guest')
        return guest_watch(text)
    return stages


def mixer_evidence(text, mode):
    times = re.findall(r'^S1-OS ALSA stereo sweep: 101/101 levels, ([1-9]\d*) us total socket time$', text, re.M)
    check(len(times) == 1, f'missing or duplicate ALSA sweep: {mode}')
    check(text.count('ALSA wrong card, missing and invalid controls, locks, same value and mic interlock OK') == 1,
          f'missing ALSA fault checks: {mode}')
    if mode == 'trial':
        check(text.count('expired volume and microphone commands discarded before ALSA write') == 1,
              'missing mixer timeout checks')
    return int(times[0])


def mute_evidence(text, mode):
    lines = text.splitlines()
    cold = 'S1-OS muted boot skipped KWS model loading'
    resume = 'S1-OS KWS released twice on mute and resumed once per successful unmute'
    ipc = 'S1-OS satellite mic datagram, Go gateway and Rust stereo readback OK'
    restart = 'S1-OS KWS child reaped and restarted once OK'
    check(lines.count(cold) == int(mode.startswith('trial')), f'wrong startup mute evidence: {mode}')
    samples = [line for line in lines if line.startswith('S1-OS KWS release:')]
    check(len(samples) == 1, f'missing or duplicate mute sample: {mode}')
    match = re.fullmatch(r'S1-OS KWS release: active=([1-9]\d*) muted=([1-9]\d*) KiB', samples[0])
    check(match and lines.count(resume) == lines.count(ipc) == lines.count(restart) == 1 and
          lines.index(samples[0]) < lines.index(resume) < lines.index(ipc) < lines.index(restart) and
          (cold not in lines or lines.index(cold) < lines.index(samples[0])), f'incomplete KWS lifecycle: {mode}')
    active, muted = map(int, match.groups())
    limit = (224 if mode == 'trial-224m' else 256) * 1024
    check(active < muted < limit, f'no available memory gain or out of range: {mode}')
    return dict(activeKiB=active, mutedKiB=muted, deltaKiB=muted - active)


KEY_PROBES = (
    'three immediate Rust restarts retained the mixer and muted state',
    'Rust owns the only ADC input fd after restart; gateway has none',
    'stale evdev action and foreign K1 sender ignored',
    'ADC loss, incomplete map, rebind and two mic key toggles OK',
)


def check_key_reader(text, mode, api, version):
    # Archived images before s1rust.16 still use the Go evdev reader.
    release = re.search(r'-s1rust\.(\d+)$', version)
    if not release or int(release[1]) < 16:
        return
    trial = mode == 'trial'
    check(api['v1/device/capabilities']['features'].get('key_input') is trial, 'wrong ADC capability')
    if trial:
        lines = text.splitlines()
        for marker in KEY_PROBES:
            check(lines.count('S1-OS ' + marker) == 1, f'missing or repeated ADC evidence: {marker}')


def embedded_dashboard(version):
    release = re.search(r'-s1rust\.(\d+)$', version)
    return bool(release and int(release[1]) >= 18)


def boot_evidence(log, mode, package):
    text = guest(log, mode, package)
    api = {key: json.loads(body) for key, body in re.findall(r'^S1-GUEST-API (\S+) (.+)$', text, re.M)}
    check_key_reader(text, mode, api, package['version'])
    dashboard = embedded_dashboard(package['version'])
    if dashboard:
        check(text.count('S1-OS embedded Go dashboard and bookmarks OK') == 1, f'missing Go dashboard: {mode}')
    pin = dashboard or '/usr/share/cmcc-speaker-ui/app.js.gz' in text
    check(api['firmware-status']['upgrade']['installedVersion'] == package['version'], f'version mismatch: {mode}')
    if api['v1/device/capabilities'].get('features', {}).get('microphone_mute'):
        check(text.count('microphone API locked mute and unmute, pending gate and recovery OK') == 1,
              f'missing microphone failure recovery: {mode}')
        if mode != 'trial' and not pin:
            check(text.count('passwordless LAN management denied and USB management available OK') == 1,
                  f'missing management policy: {mode}')
    check('voice boot and KWS restart left media volume unchanged' in text, f'volume check missing: {mode}')
    check(text.count('runtime API matched KWS RssAnon, mute, stale PID and restart OK') == 1,
          f'runtime snapshot checks missing: {mode}')
    if mode == 'trial':
        check('8 same-value commands, 8 steps, limit and audio trace OK' in text, 'missing input replay')
        check(text.count('Rust trace after restart: failed write retained, same-value reports skipped') == 1,
              'missing Rust trace after restart')
        if '/usr/share/cmcc-kws/cpu.conf' in text:
            check(text.count('S1-OS satellite source PID, ESPHome level, Sendspin mute/restore and 3 ORT mappings OK') == 1,
                  'missing satellite PID or model mapping check')
        check_replay(text)
        check_api_history(text)
    else:
        policy = 'optional PIN: LAN and USB management including history OK' if pin else 'passwordless non-USB history denied OK'
        check(text.count(policy) == 1, 'management access check missing')
        check(text.count('gateway restart restored saved level and accepted next absolute command') == 1,
              f'missing gateway restart: {mode}')
    memory = {name: int(pss) for name, pss in re.findall(r'^S1-OS (\S+) Pss: (\d+) kB', text, re.M)}
    check(set(memory) == set(PROCESSES), f'process list mismatch: {mode}')
    memory['MemAvailable'] = int(re.search(r'S1-OS MemAvailable:\s+(\d+) kB', text)[1])
    hashes = {name: value for value, name in re.findall(r'^([a-f0-9]{64})  (/usr/\S+)$', text, re.M)}
    check('/usr/bin/cmcc-web' in hashes and '/usr/share/licenses/cmcc-kws/MODEL-NOTICE' in hashes,
          f'installed file list incomplete: {mode}')
    return memory, hashes, api['v1/health']['version']


def check_assets(out, installed, *, archive=False, version=''):
    ui = out / 'source' / UI if archive else UI
    expected = {'/usr/bin/cmcc-sserverd': rust_binary(out, archive),
                '/usr/bin/linux-voice-assistant-cpp': out / 'test/voice'}
    if not embedded_dashboard(version):
        for name in ('index.html', 'style.css.gz', 'app.js.gz', 'speaker.svg'):
            expected['/usr/share/cmcc-speaker-ui/' + name] = ui / name
    for path in (out / 'kws/usr').rglob('*'):
        if path.is_file():
            expected['/' + str(path.relative_to(out / 'kws'))] = path
    check(set(installed) == set(expected) | {'/usr/bin/cmcc-web'}, 'packaged asset list differs from tested files')
    for name, path in expected.items():
        check(installed[name] == digest(path), f'packaged file differs from test input: {name}')


def runtime_files(out, installed):
    """Bind the complete S1 runtime cache to the guest and the graph operator list."""
    root = out / 'runtime'
    targets = {'libonnxruntime.so': '/usr/lib/libonnxruntime.so',
               'LICENSE': '/usr/share/licenses/cmcc-kws/sherpa-ort-1.28.2-LICENSE',
               'ThirdPartyNotices.txt': '/usr/share/licenses/cmcc-kws/sherpa-ort-1.28.2-ThirdPartyNotices.txt'}
    names = [*targets, 'operators.config']
    for name in [*names, 'SHA256SUMS']:
        path = root / name
        check(path.is_file() and not path.is_symlink() and path.stat().st_size, f'invalid runtime file: {name}')
    hashes = {name: digest(root / name) for name in names}
    expected = sorted(f'{value}  {name}' for name, value in hashes.items())
    check(sorted((root / 'SHA256SUMS').read_text().splitlines()) == expected, 'incomplete S1 ORT manifest')
    check(all(hashes[name] == installed.get(target) for name, target in targets.items()),
          'S1 ORT cache differs from installed runtime or notices')
    graphs = ['decoder.ort', 'encoder.int8.ort', 'joiner.int8.ort']
    config = (root / 'operators.config').read_text()
    check(re.findall(r'^# - (.*)$', config, re.M) == [f'/models/{name}' for name in graphs] and
          all(re.search(rf'^{domain};\d+;\w', config, re.M) for domain in ('ai\\.onnx', 'com\\.microsoft')),
          'unexpected S1 ORT operator list')
    return hashes


def usb_note(path, package, package_hash, minimum):
    if not path:
        return '本次未附 USB 只读预检。'
    data = json.loads(path.read_text())
    check(data['model'] == 'CMCC-S1' and data['candidateSha256'] == package_hash and
          data['candidate'] == package['version'] and data['candidateKernel'] == package['kernel'] and
          data['minimumStageBytes'] == minimum and data['bootMode'] == 'nand' and data['recoveryReady'] is True,
          'USB snapshot does not match this candidate')
    available = data['actualStageFreeBytes']
    space = ('设备未报告暂存可用量，升级前还要核实。' if available is None else
             f'当时暂存可用 {available:,} B，' + ('达到要求。' if available >= minimum else '空间不足。'))
    warning = (' **局域网可能免登录控制设备。建议在设置中启用 Wi-Fi 登录 PIN。**'
               if data['webAuth'] == 'off' and data['webListen'] == 'any' else '')
    return (f"{data['checkedAt']} 读取的 S1 运行 `{data['installed']}`，Linux `{data['kernel']}`，"
            f"NAND 启动，Recovery 就绪。{space}\n\n管理范围 `{data['webListen']}`，登录策略 `{data['webAuth']}`。{warning}")


def compare_kws(candidate, reference, candidate_path, reference_path):
    """Check all trials against a full API library with the same graphs and runtime."""
    def signature(log, library):
        check(log.count('sherpa library sha256=') == 1 and
              f'sherpa library sha256={digest(library)}' in log.splitlines(), 'wrong KWS library')
        corpus = re.findall(r'^corpus sha256=([0-9a-f]{64})$', log, re.M)
        check(len(corpus) == 1, 'KWS comparison requires a complete corpus')
        result = [corpus[0]]
        for group, count in [('clips', 52), ('holdout', 60)]:
            patterns = re.findall('^' + group + r' pattern=([01]{60})$', log, re.M)
            check(len(patterns) == 1, 'missing or duplicate hit pattern')
            total = patterns[0].count('1')
            check(f'{group}: {total}/60 positive trials, 0/{count} negative triggers' in log.splitlines(),
                  'KWS pattern and totals disagree')
            result.append(patterns[0])
        check('20/20 keyword offsets detected once each' in log.splitlines(), 'missing offset checks')
        return result

    check(digest(candidate_path) != digest(reference_path), 'identical KWS libraries')
    check(signature(candidate, candidate_path) == signature(reference, reference_path),
          'KWS corpus or individual hits differ')
    return {'referenceBytes': reference_path.stat().st_size, 'candidateBytes': candidate_path.stat().st_size,
            'referenceSha256': digest(reference_path), 'candidateSha256': digest(candidate_path)}


def stream_evidence(text, minutes):
    """Validate the checkpoints emitted by services/cmcc-kws/test.py, including the last one."""
    check(1 <= minutes <= 1440, 'invalid stream duration')
    check('Traceback' not in text and 'AssertionError' not in text, 'failed stream')
    stats = r"\{'VmHWM': (\d+), 'VmRSS': (\d+), 'RssAnon': (\d+), 'Threads': (\d+)\}"
    reset = re.findall(r'^64 alternating resets: warm=.*?, end=' + stats + r' \(KiB, threads\)$', text, re.M)
    check(len(reset) == 1, 'missing or duplicate reset baseline')
    high, rss, before, threads = map(int, reset[0])
    check(threads == 1 and 0 < before <= rss <= high <= 65536, 'invalid reset baseline')
    rows = re.findall(r'^continuous audio=(\d+\.\d+)s positives=(\d+) ' + stats + '$', text, re.M)
    expected = sorted({1, minutes, *range(10, minutes + 1, 10)})
    check([int(row[1]) for row in rows] == expected and text.count('continuous audio=') == len(rows),
          'incomplete stream checkpoints')
    elapsed = 0
    for seconds, count, *fields in rows:
        peak, rss, anon, threads = map(int, fields)
        check(float(seconds) > elapsed and float(seconds) >= int(count) * 60, 'invalid audio duration')
        check(threads == 1 and 0 < anon <= rss <= peak <= 65536 and anon <= before + 4096,
              'stream exceeded memory or thread limit')
        high = max(high, peak)
        elapsed = float(seconds)
    return dict(audioSeconds=elapsed, positives=minutes, startAnonKiB=before, endAnonKiB=anon,
                deltaAnonKiB=anon - before, peakRssKiB=high, threads=threads)


def publish(out, logs, record, baseline=None, *, stream_minutes=0):
    memory, files, version = boot_evidence(logs / 'trial-224m.log', 'trial', record['candidate'])
    check('/229376K available' in (logs / 'trial-224m.log').read_text(errors='replace'), 'wrong low-memory guest')
    check(files == record['installed'] and version == record['rust'], 'low-memory trial differs')
    record['memoryKiB']['trial-224m'] = memory
    record['muteMemory'] = {name: mute_evidence((logs / f'{name}.log').read_text(errors='replace'), name)
                            for name in (*BOOTS, 'trial-224m')}
    record['mixerSweepUs'] = {name: mixer_evidence((logs / f'{name}.log').read_text(errors='replace'),
                                                 'trial' if name == 'trial-224m' else name)
                              for name in (*BOOTS, 'trial-224m')}
    record['resources'] = resources(out, logs, record)
    if (logs / 'trial-mic.log').is_file():
        record['trialMic'] = mic_evidence(logs, record)
    if (logs / 'trial-watch.log').is_file():
        record['trialWatch'] = mic_evidence(logs, record, watch=True)
    if 'peers' in record or any((logs / name).exists() for name in peer.LOGS):
        record['peers'] = peer.summarize(logs, record)
    if any((logs / name).is_file() for name in service_trial.LOGS):
        record['serviceTrial'] = service_trial.evidence(logs, record)
    if any((logs / name).is_file() for name in service_cold.LOGS):
        record['serviceCold'] = service_cold.summarize(logs, record)
    if (logs / 'ram-prior.json').is_file():
        record['ramPair'] = ram_pair.summarize(logs, record)
    if any((logs / name).exists() for name in ram_pair.STEADY_LOGS):
        record['ramSteady'] = ram_pair.steady_summary(logs, record)
    if any((logs / name).exists() for name in kernel_pair.LOGS):
        record['kernelPair'] = kernel_pair.summarize(out, logs, record)
    if any((logs / name).exists() for name in nand_health.LOGS):
        record['badData'] = nand_health.summarize(logs, record)
    bench = logs / 'mixer-bench.log'
    if bench.is_file():
        record['mixerBench'] = measurements(bench.read_text(errors='replace'),
                                            record['installed']['/usr/bin/cmcc-sserverd'],
                                            record['candidate']['kernel'])
    web = logs / 'web-bench.log'
    if web.is_file():
        record['webBench'] = web_measurements(web.read_text(errors='replace'), record['installed'], record['candidate'])
    voice = (logs / 'voice.log').read_text()
    streams = {}
    if stream_minutes:
        streams['voice.log'] = stream_evidence(voice, stream_minutes)
    for path in sorted(logs.glob('stream-*.log')):
        minutes = int(path.stem.removeprefix('stream-'))
        streams[path.name] = stream_evidence(path.read_text(), minutes)
    record['streams'] = streams
    before, after = logs / 'kws-background-previous.log', logs / 'kws-background-current.log'
    if before.exists() or after.exists():
        record['kwsBackground'] = compare_background(before.read_text(), after.read_text(), record['installed'])
    if any((logs / name).exists() for name in ('graphs-previous.log', 'graphs-current.log')):
        record['modelReplay'] = compare_graphs(logs, record['installed'])
    before, after = logs / 'ort-reference.log', logs / 'ort-candidate.log'
    if before.exists() or after.exists():
        record['ortComparison'] = compare_runtime(before.read_text(), after.read_text(), record['installed'])
        check(record['ortComparison']['current']['runtimeBytes'] == (out / 'kws/usr/lib/libonnxruntime.so').stat().st_size,
              'candidate ORT size differs')
        record['runtimeFiles'] = runtime_files(out, record['installed'])
        for name, copy in [('operators.config', 'runtime-operators.config'), ('SHA256SUMS', 'runtime.sha256')]:
            shutil.copyfile(out / 'runtime' / name, logs / copy)
    if baseline:
        sample = json.loads(baseline.read_text())
        previous = record['previous']
        check(sample['board'] == {'model': 'CMCC-S1', 'bootMode': 'nand', 'kernel': previous['kernel'],
                                  'version': previous['version']}, 'baseline differs from previous release')
        check(describe(sample['readings']) == sample['summary'], 'invalid baseline summary')
        record['baseline'] = {'startedAt': sample['startedAt'], 'summary': sample['summary'], 'sha256': digest(baseline)}
    record['logs'] = {p.name: digest(p) for p in sorted(logs.iterdir()) if p.name != 'results.json'}
    (logs / 'results.json').write_text(json.dumps(record, ensure_ascii=False, indent=2) + '\n')
    render(out, logs, record, (logs / 'target.log').read_text(), voice)


def run(args):
    import archive_release
    # Vue is a separate signed-service fixture, no longer part of rootfs.
    subprocess.run(['make', '-s', 'BOARD=cmcc-s1', 'speaker-os-ui'], check=True)
    originals = archive_release.source_hashes()
    out = args.out
    now = datetime.now(timezone.utc)
    logs = out / 'evidence' / now.strftime('%Y%m%dT%H%M%SZ')
    logs.mkdir(parents=True)
    print(f'Evidence: {logs}', flush=True)
    candidate, old = manifest(out / PACKAGE), manifest(args.previous_package)
    inputs = {name: out / name for name in (*IMAGES, 'virt/Image', 'rootfs/rootfs.cpio.xz', 'trial/rootfs.cpio.xz',
                                            'kernel/.config', 'trial/kernel/.config', 'virt/.config', 'rootfs/.config')}
    inputs.update(previous_package=args.previous_package, previous_recovery=args.previous_recovery / 'recovery.img')
    files = {name: digest(path) for name, path in inputs.items()}
    verify_inputs(out, candidate, files)
    minimum = (out / PACKAGE).stat().st_size + (4 << 20)
    usb = usb_note(args.preflight, candidate, files[PACKAGE], minimum)

    def test(name, *cmd, cwd=None):
        print(f'Checking {name}', flush=True)
        path = logs / (name + '.log')
        with path.open('wb') as stream:
            proc = subprocess.run(cmd, cwd=cwd, stdout=stream, stderr=subprocess.STDOUT)
        text = path.read_text(errors='replace')
        if proc.returncode:
            raise SystemExit(f'{path} failed\n' + '\n'.join(text.splitlines()[-30:]))
        return text

    dual = (out/'kernel/radio.sha256').is_file()
    flags = ['--dual-radio'] if dual else []
    make = ('make', '-s', 'BOARD=cmcc-s1', 'S1_RADIO=dual' if dual else 'S1_RADIO=stock')
    if dual:
        test('radio-selector', *make, 'test-speaker-os-radio')
    test('acceptance-tests', sys.executable, HERE / 'test_acceptance.py', '-v')
    test('peer-tests', sys.executable, HERE / 'test_peer.py', '-v')
    test('key-switch-tests', sys.executable, HERE / 'test_service_keys.py', '-v')
    test('images', sys.executable, HERE / 'images.py', out, *flags)
    test('board-faults', sys.executable, HERE / 'check_board_faults.py', out / 'images/linux.dtb', *flags)
    test('kernel-profiles', sys.executable, HERE / 'check_kernel_profiles.py', out)
    test('trial-image', sys.executable, HERE / 'trial.py', out, '--check-only')
    test('package', *make, 'verify-speaker-os-upgrade')
    test('previous', 'go', 'run', './cmd/cmcc-upgrade', 'verify', args.previous_package.resolve(), cwd='app/webui')
    test('target', *make, 'verify-speaker-os-target')
    test('rust', *make, 'test-sserverd')
    test('go', 'go', 'test', '-count=1', '-race', './...', cwd='app/webui')
    test('go-s1', 'go', 'test', '-count=1', '-race', '-tags', 's1services', './...', cwd='app/webui')
    test('volume', sys.executable, 'services/cmcc-sserverd/tests/volume_reference.py')
    test('api', args.spec_python, 'docs/s1-rust/check.py')
    test('usb-tests', *make, 'test-speaker-os-usb')
    if os.environ.get('USB_PYTHON'):
        test('transport', os.environ['USB_PYTHON'], HERE / 'transport.py', out)
    ui = test('ui', 'node', 'tools/test-speaker-ui.cjs', logs)
    for width in (360, 1100):
        check(f'PASS {width}px' in ui and f'PASS voice {width}px' in ui and f'PASS events {width}px' in ui and
              all((logs / f'{view}-{width}.png').stat().st_size for view in ('remote', 'voice', 'muted', 'mic-pending', 'events', 'sources')),
              f'UI {width}px')
    voice = test('voice', *make, 'test-speaker-os-voice')
    check(re.findall(r' hits=(\d+),', voice) == ['0', '0', '1', '1'] and '64 alternating resets:' in voice and
          'KWS private file mappings: 3/3 ORT graphs' in voice and
          'PASS: HA speech only, old local preference preserved, no local model or rate change' in voice and
          'PASS: ESPHome board volume, mute, restore, failed write, no optimistic update or echo' in voice and
          'PASS: ESPHome mic gate, failed mute and unmute, muted PCM ignored, one helper on resume' in voice and
          'PASS: WAK4 primary progress after restart and unmute, one acoustic hit, no beam hits' in voice and
          'PASS: sherpa restart' in voice and 'PASS cmcc-s1: 36 entities' in voice, 'voice evidence incomplete')
    comparison = None
    if os.environ.get('KWS_REFERENCE_LIB'):
        # Bind just one reference file over the staged .so in a fresh, read-only
        # container. Everything else, including the model files, stays identical.
        library = Path(os.environ['KWS_REFERENCE_LIB']).resolve(strict=True)
        check(library.is_file() and os.environ.get('KWS_CORPUS'), 'need reference library and KWS_CORPUS')
        reference = test('kws-reference', *make, 'test-speaker-os-kws', 'KWS_STREAM_MINUTES=',
                         f'KWS_COMPARE_LIBRARY={library}')
        comparison = compare_kws(voice, reference, out / 'kws/usr/lib/libsherpa-onnx-c-api.so', library)
    if os.environ.get('KWS_REFERENCE_RUNTIME'):
        reference = Path(os.environ['KWS_REFERENCE_RUNTIME']).resolve(strict=True)
        check(reference.is_file() and os.environ.get('KWS_CORPUS'), 'need a reference ORT and KWS_CORPUS')
        prior = test('ort-reference', *make, 'test-speaker-os-kws-background', f'KWS_COMPARE_RUNTIME={reference}')
        current = test('ort-candidate', *make, 'test-speaker-os-kws-background', 'KWS_COMPARE_RUNTIME=')
        compared = compare_runtime(prior, current)
        check(compared['previous']['inputs']['/usr/lib/libonnxruntime.so'] == digest(reference) and
              compared['previous']['runtimeBytes'] == reference.stat().st_size, 'wrong reference ORT')
    if os.environ.get('KWS_PREVIOUS_TREE'):
        previous = Path(os.environ['KWS_PREVIOUS_TREE']).resolve(strict=True)
        with matched_detector(previous, out / 'kws') as control:
            for label, tree in [('previous', control), ('current', out / 'kws')]:
                test('kws-background-' + label, *make, 'test-speaker-os-kws-background', f'KWS_BENCH_TREE={tree}')
    test('test-tools', *make, 'speaker-os-test-tools')
    test('verified-services', *make, 'test-speaker-os-services', 'SERVICE_COLD=1')
    for name in ('service-trial.log', *service_cold.LOGS):
        shutil.copyfile(out / name, logs / name)
    if os.environ.get('PEER_PYTHON'):
        for protocol in peer.PROTOCOLS:
            test('run-peer-' + protocol, os.environ['PEER_PYTHON'], HERE / 'peer.py', out, protocol)
            name = f'peer-{protocol}.log'
            shutil.copyfile(out / 'virt' / name, logs / name)
    for mode in ('trial-mic', 'trial-watch'):
        test('run-' + mode, sys.executable, HERE / 'verify.py', out, '--mode', mode)
        shutil.copyfile(out / f'virt/{mode}.log', logs / f'{mode}.log')
    test('run-trial-lowmem', sys.executable, HERE / 'verify.py', out, '--mode', 'trial-lowmem')
    shutil.copyfile(out / 'virt/trial-224m.log', logs / 'trial-224m.log')
    for mode in (*BOOTS, 'recovery', 'install', 'cross'):
        cmd = [sys.executable, HERE / 'verify.py', out, '--mode', mode]
        if mode == 'cross':
            cmd.extend(['--previous-package', args.previous_package, '--previous-recovery', args.previous_recovery])
        test('run-' + mode, *cmd)
        labels = [mode] if mode != 'cross' else [m + s for m in ('recovery', 'install') for s in VARIANTS[1:]]
        for label in labels:
            shutil.copyfile(out / 'virt' / f'{label}.log', logs / f'{label}.log')
    test('run-bad-data', sys.executable, HERE / 'verify.py', out, '--mode', 'bad-data')
    for name in nand_health.LOGS:
        shutil.copyfile(out / 'virt' / name, logs / name)
    if os.environ.get('RAM_PREVIOUS_OS'):
        prior_os = Path(os.environ['RAM_PREVIOUS_OS']).resolve(strict=True)
        ram_pair.run(out, logs, prior_os)
        if os.environ.get('RAM_STEADY') == '1':
            ram_pair.run(out, logs, prior_os, steady=True)
    if os.environ.get('KERNEL_PREVIOUS_OS'):
        kernel_pair.run(out, logs, Path(os.environ['KERNEL_PREVIOUS_OS']).resolve(strict=True), candidate, files)
    for name, path in inputs.items():
        check(digest(path) == files[name], f'input changed during verification: {name}')
    memory, installed, rust = {}, {}, ''
    for mode in BOOTS:
        memory[mode], hashes, version = boot_evidence(logs / f'{mode}.log', mode, candidate)
        check(not installed or (installed == hashes and rust == version), f'different packages: {mode}')
        installed, rust = hashes, version
    check_assets(out, installed, version=candidate['version'])
    for suffix in VARIANTS:
        expected = old if suffix == '-old-package' else candidate
        verify = guest(logs / f'recovery{suffix}.log', 'recovery', candidate)
        install = guest(logs / f'install{suffix}.log', 'install', candidate)
        check(f"Verified CMCC-S1 firmware {expected['version']} (Linux {expected['kernel']})" in verify and
              'rejected a truncated copy' in verify and 'mismatched confirmation refused' in install and
              'simulated boot write failure retained package' in install and
              f"installed {expected['version']}, boot and system read back, misc cleared, settings retained" in install,
              f'incomplete recovery evidence {suffix}')
    record = dict(timestamp=now.isoformat(timespec='seconds'), candidate=candidate, previous=old,
                  sha256=files, installed=installed, memoryKiB=memory, rust=rust, minimumStageBytes=minimum,
                  usb=usb)
    if comparison:
        record['kwsComparison'] = comparison
    if args.mixer_bench:
        shutil.copyfile(args.mixer_bench, logs / 'mixer-bench.log')
    if args.web_bench:
        shutil.copyfile(args.web_bench, logs / 'web-bench.log')
    test('preview', 'node', 'tools/preview-speaker-ui.mjs', candidate['version'], candidate['kernel'],
         rust, out / 'preview.html')
    archive_release.manifests(out, logs, originals)
    publish(out, logs, record, args.baseline, stream_minutes=int(os.environ.get('KWS_STREAM_MINUTES') or 0))


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('out', type=Path)
    parser.add_argument('previous_recovery', type=Path)
    parser.add_argument('previous_package', type=Path)
    parser.add_argument('--spec-python', default=sys.executable)
    parser.add_argument('--preflight', type=Path)
    parser.add_argument('--baseline', type=Path)
    parser.add_argument('--mixer-bench', type=Path)
    parser.add_argument('--web-bench', type=Path)
    try:
        run(parser.parse_args())
    except (KeyError, OSError, ValueError, tarfile.TarError) as error:
        sys.exit(f'S1 acceptance stopped: {error}')
