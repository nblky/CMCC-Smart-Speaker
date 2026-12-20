#!/usr/bin/env python3
# SPDX-License-Identifier: GPL-2.0-only
"""Run on the ARM64 builder. Verify final target ABI and the ESPHome contract."""
from pathlib import Path
import re
import subprocess

from bluetooth import check_receiver

root = Path('/build/cmcc-s1/target')
source, = root.parent.glob('build/linux-voice-assistant-cpp-*/buildroot/package/thirdreality/linux-voice-assistant-cpp')
upstream = Path('/project/.cache/sources')


def check(condition, label):
    if not condition:
        raise SystemExit(f'S1 check failed: {label}')


for name in ('api.proto', 'api_options.proto'):
    generated = (source / 'proto' / name).read_text().replace('esphome_log', 'log')
    check(generated == (upstream / f'esphome-2026.12.1-{name}').read_text(), name)
ids = (source / 'src/protocol/proto_ids.h').read_text()
check('kEspHomeVersion[] = "2026.12.1"' in ids, 'release version')
check('kApiVersionMajor = 1;' in ids and 'kApiVersionMinor = 20;' in ids, 'Native API version')
expected = dict(re.findall(r'message (\w+) \{\s*option \(id\) = (\d+);',
                           (source / 'proto/api.proto').read_text()))
used = dict(re.findall(r'kId(\w+)\s*=\s*(\d+);', ids))
check(len(used) >= 57, 'message table')
for key, value in used.items():
    check(expected.get(key) == value, f'{key} message ID')
print(f'ESPHome 2026.12.1 API 1.20, both proto files and {len(used)} message IDs OK')

check_receiver(root)

radio = Path('/staged/radio')
if radio.is_dir():
    from radio_package import check_radio
    check_radio(root, radio)
else:
    check(not (root / 'etc/init.d/S38cmcc-s1-radio').exists(), 'unexpected radio loader')
    check(not list((root / 'lib/modules').glob('aic8800*.ko')), 'unexpected AIC module')

voice = root / 'usr/bin/linux-voice-assistant-cpp'
needed = re.findall(r'\(NEEDED\).*\[(.*?)\]', subprocess.check_output(['readelf', '-d', voice], text=True))
lite, = [lib for lib in needed if lib.startswith('libprotobuf-lite.so.')]
check((root / 'usr/lib' / lite).is_file(), 'protobuf-lite unavailable')
for pattern in ('libprotobuf.so*', 'liblva_speech.so*'):
    check(not list((root / 'usr/lib').glob(pattern)), f'unexpected runtime: {pattern}')
check(b'ggml-tiny.en-q5_1.bin' not in voice.read_bytes(), 'local Whisper model reference')
check(voice.stat().st_size <= 3 * 1024 * 1024, 'S1 voice binary exceeds 3 MiB')
print(f'HA speech, {lite}, {voice.stat().st_size} bytes, {len(needed)} direct libraries OK')

# Exercise the installed parser without starting capture or loading preferences.
# Put --help last so a removed option cannot pass just by returning early.
def voice_cli(*args):
    return subprocess.run(['chroot', root, '/usr/bin/linux-voice-assistant-cpp', *args, '--help'],
                          stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True, timeout=10)


help_result = voice_cli('--voice-backend', 'ha')
check(help_result.returncode == 0 and '--voice-backend ha' in help_result.stdout and
      '--stt-' not in help_result.stdout and '--tts-' not in help_result.stdout, 'HA-only CLI help')
for option, value in (('--voice-backend', 'local'), ('--stt-model', '/test'),
                      ('--stt-model-url', 'invalid'), ('--tts-threads', '3')):
    result = voice_cli(option, value)
    check(result.returncode == 2 and option in result.stdout, f'reject obsolete argument {option} {value}')
print('HA-only voice CLI and four obsolete argument rejections OK')

# Check the installed audio graph, not just the build-time overlay. The PDM
# device exposes eight slots for the four mics. Never treat the reference as speech.
alsa = (root / 'etc/asound.conf').read_text()
board = (root / 'etc/default/cmcc-web').read_text().splitlines()
check('export CMCC_CAPTURE_CHANNELS=10' in board and 'export CMCC_REF_CHANNELS=8,9' in board, 'array geometry')
gate = alsa.split('pcm.cmcc_capture_gate {', 1)[1].split('\n}', 1)[0]
check('slave.pcm "hw:CMCCS1,1"' in gate and 'name "CMCC Mic Capture Switch"' in gate, 'capture gate')
multi = alsa.split('pcm.cmcc_array48 {', 1)[1].split('\n}', 1)[0]
for line in ('slaves.mic.pcm "cmcc_capture_gate"', 'slaves.mic.channels 8',
             'slaves.ref.pcm "hw:CMCCS1,5"', 'slaves.ref.channels 2'):
    check(line in multi, line)
bindings = re.findall(r'bindings\.(\d+)\s*\{\s*slave (\w+) channel (\d+)\s*\}', multi)
check(sorted(bindings) == [(str(i), 'mic' if i < 8 else 'ref', str(i % 8)) for i in range(10)], 'PCM bindings')
print('S1 capture switch, eight PDM slots and two TDM reference channels OK')

count = dynamic = 0
for file in root.rglob('*'):
    if file.is_symlink() or not file.is_file():
        continue
    with file.open('rb') as input_file:
        header = input_file.read(20)
    if header[:4] != b'\x7fELF':
        continue
    check(header[4:6] == b'\x02\x01' and header[18:20] == b'\xb7\0', str(file))
    count += 1
    if b'NEEDED' in subprocess.check_output(['readelf', '-d', file]):
        subprocess.run(['chroot', root, '/lib/ld-linux-aarch64.so.1', '--list', '/' + str(file.relative_to(root))],
                       stdout=subprocess.DEVNULL, check=True)
        dynamic += 1
for component in ('cmcc-web', 'cmcc-kws', 'linux-voice-assistant-cpp', 'amixer', 'pulseaudio'):
    path = f'/usr/bin/{component}'
    check((root / path.lstrip('/')).is_file(), path)
subprocess.run(['chroot', root, '/usr/bin/cmcc-sserverd', '--version'], check=True)
check((root/'etc/init.d/S51cmcc-services').is_file() and
      b'service updates disabled without an OS trust key' in (root/'usr/bin/cmcc-web').read_bytes(), 'S1 service selector')
check(b'assets/speaker.js' in (root/'usr/bin/cmcc-web').read_bytes() and
      not any((root/'usr/share/cmcc-speaker-ui').iterdir()), 'expected only the embedded Go dashboard')
trust = root/'etc/cmcc-s1-service.pub'
check(not trust.is_symlink() and (not trust.exists() or (trust.is_file() and trust.stat().st_size == 32 and
      trust.stat().st_mode & 0o777 == 0o444)), 'invalid OS service trust key')
print(f'S1 service selector in gateway, trust key configured: {trust.exists()}')
check((root/'etc/cmcc-s1-rust-mixer').read_text().strip() == 'cmcc-sserverd', 'mixer selection')
check((root/'etc/fstab').read_text().count('tmpfs /var/lib/pulse tmpfs mode=0700,size=1m,nodev,nosuid,noexec 0 0') == 1,
      'PulseAudio state must use bounded tmpfs')
for file in ('opt/cmcc-factory-wake', 'usr/lib/libtensorflowlite_c.so', 'usr/share/thirdreality/tts',
             'usr/bin/mpv', 'usr/bin/sqlite3', 'usr/bin/hb-subset', 'lib/libgfortran.so.5', 'lib/libgomp.so.1'):
    check(not (root / file).exists(), file)
check(not list((root / 'usr/share/cmcc-kws').glob('*.onnx')), 'duplicate ONNX data')
check(len(list((root / 'usr/share/cmcc-kws').glob('*.ort'))) == 3, 'ORT models')
check((root / 'usr/share/cmcc-kws/base.txt').read_bytes() == b'', 'KWS stream base must be an empty file')
check((root / 'usr/share/cmcc-kws/cpu.conf').read_text().splitlines() == [
    'SessionConfig.session.use_memory_mapped_ort_model=1',
    'SessionConfig.session.use_ort_model_bytes_for_initializers=1',
    'SessionConfig.session.disable_prepacking=1', 'EnableCpuMemArena=0'], 'KWS session settings')
# The KWS library is a deliberately private subset. Audit the final installed
# ELF pair as Buildroot may re-strip it or reuse files from an older build.
runtime = root / 'usr/lib/libonnxruntime.so'
check(0 < runtime.stat().st_size <= 5 * 1024 * 1024, 'S1 ORT runtime exceeds 5 MiB or is empty')
check('Library soname: [libonnxruntime.so]' in subprocess.check_output(['readelf', '-d', runtime], text=True),
      'S1 ORT ABI name')
check('OrtGetApiBase@@VERS_1.28.2' in subprocess.check_output(['readelf', '-Ws', runtime], text=True),
      'S1 ORT entry point')
print(f'ORT 1.28.2 S1 runtime {runtime.stat().st_size} bytes, C ABI OK')
kws = root / 'usr/bin/cmcc-kws'
api = root / 'usr/lib/libsherpa-onnx-c-api.so'
required = set(re.findall(r' U (SherpaOnnx\w+)$', subprocess.check_output(
    ['nm', '-D', '--undefined-only', kws], text=True), re.M))
exports = {line.split()[-1] for line in subprocess.check_output(
    ['nm', '-D', '--defined-only', api], text=True).splitlines() if line.strip()}
check(exports == required and len(required) == 11, 'sherpa KWS exports')
check(api.stat().st_size <= 1536 * 1024, 'sherpa KWS library exceeds 1.5 MiB')
print(f'KWS library {api.stat().st_size} bytes, {len(exports)} required C API exports, no extras')
for notice in ('MODEL-NOTICE', 'model-inputs.sha256', 'sherpa-onnx-v2.0.4-LICENSE', 'sherpa-dependencies.txt',
               'sherpa-ort-1.28.2-LICENSE', 'sherpa-ort-1.28.2-ThirdPartyNotices.txt'):
    check((root / 'usr/share/licenses/cmcc-kws' / notice).stat().st_size > 0, notice)
print(f'{count} ARM64 ELF files, {dynamic} dynamic dependency checks and single model set OK')
