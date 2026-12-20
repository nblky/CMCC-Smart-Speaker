#!/usr/bin/env python3
# SPDX-License-Identifier: GPL-2.0-only
"""Read-only CMCC-S1 USB checks. Never uploads, stages, reboots or changes volume."""
import argparse
from datetime import datetime, timezone
import hashlib
import http.client
import json
from pathlib import Path
import re
import sys
import tarfile

USB_ADDRESS = '192.168.78.1'


def check(condition, message):
    if not condition:
        raise ValueError(message)


def read_status(path):
    # Fixed device address. No proxies, redirect following or credential storage.
    conn = http.client.HTTPConnection(USB_ADDRESS, timeout=5)
    try:
        conn.request('GET', '/api/' + path, headers={'Accept': 'application/json'})
        response = conn.getresponse()
        check(response.status == 200, f'{path} HTTP {response.status}, check USB access or login settings')
        body = response.read(512 * 1024 + 1)
        check(len(body) <= 512 * 1024, f'{path} response too large')
        data = json.loads(body)
        check(isinstance(data, dict), f'{path} invalid status')
        return data
    finally:
        conn.close()


def check_services(get, trial, *, trial_mic=None, require_keys=False):
    check(trial_mic is None or (trial and trial_mic in ('open', 'closed')), 'invalid trial mic stage')
    health = get('v1/health')
    capabilities = get('v1/device/capabilities')
    check(health['service'] == 'cmcc-sserverd' and isinstance(health['version'], str) and health['version'], 'Rust service')
    for data in (health, capabilities):
        check(data['model'] == 'CMCC-S1' and type(data['api_version']) is int and data['api_version'] == 1, 'Rust API')
    if require_keys:
        check(capabilities.get('features', {}).get('key_input') is True, 'S1 ADC input not claimed by Rust')
    hw = capabilities['hardware']
    check(hw['microphones'] == 4 and hw['led_count'] == 12 and hw['capture_rate_hz'] == 16000
          and hw['playback_rate_hz'] == 48000, 'S1 capabilities')
    audio = get('v1/audio')
    check(type(audio['mediaMuted']) is bool and type(audio['micMuted']) is bool, 'invalid mute flags')
    check('micPending' not in audio, 'microphone hardware state unconfirmed')
    percent = audio['percent']
    check(type(percent) is int and 1 <= percent <= 100, 'invalid restore volume')
    check(type(audio['level']) is int and audio['level'] == (0 if audio['mediaMuted'] else percent), 'audio state')
    check(type(audio['step']) is int and audio['step'] == max(1, (percent * 12 + 50) // 100), 'volume step')
    if trial:
        check(audio['micMuted'] == (trial_mic != 'open') and audio['mediaMuted'] and percent == 8,
              'unexpected trial mic or media settings')
        check(get('session')['listen'] == 'usb', 'trial Web management must be USB-only')
        sounds = get('sound-settings')
        check(all(sounds[key] is False for key in ('startup', 'operation', 'wake')), 'trial prompts enabled')
        # The initial check must remain strict after adding manual mic checks.
        history = get('v1/audio/events')
        trace = history['events']
        check(history['truncated'] is False and isinstance(trace, list) and len(trace) <= 32,
              'incomplete trial startup history')
        phases = ('offline', 'idle') if trial_mic is None else ('offline', 'idle', 'listening', 'thinking', 'speaking', 'error')
        check(all(isinstance(row, dict) and set(row) == {'phase', 'atMs'} and
                  row['phase'] in phases and type(row['atMs']) is int and row['atMs'] >= 0
                  for row in trace), 'unexpected trial audio activity')
    voice = get('voice')
    runtime = get('v1/device/runtime')
    firmware = get('firmware-status')
    check(runtime['firmware'] == firmware['upgrade']['installedVersion'] and
          runtime['kernel'] == firmware['kernel'].split()[1] and runtime['version'] == health['version'],
          'runtime version mismatch')
    total, available, wake = runtime['totalKiB'], runtime['availableKiB'], runtime['kwsAnonKiB']
    check(type(total) is type(available) is int and 0 <= available <= total <= 262144 and total > 0,
          'invalid runtime memory')
    words = voice.get('wakeWords')
    if words is None:
        check(voice['wakeWord'] == '和苗和苗', 'unexpected fixed keyword')
    else:
        check(isinstance(words, list) and 1 <= len(words) <= 2 and
              all(isinstance(w, dict) and w.get('label') for w in words) and
              voice['wakeWord'] == '、'.join(w['label'] for w in words) and
              (audio['micMuted'] or voice.get('wakeApplied') is True), 'configured keywords not loaded')
    check(voice['wakeAvailable'] is True, 'wake program unavailable')
    if audio['micMuted']:
        check(voice['phase'] == 'muted' and not voice['microphoneDbfs'], 'voice mute state')
        check(runtime['voicePhase'] == 'muted' and wake is None, 'unexpected muted wake process')
    else:
        check(voice['phase'] in ('idle', 'listening', 'thinking', 'speaking'), 'voice service not ready')
        check(runtime['voicePhase'] in ('idle', 'listening', 'thinking', 'speaking') and
              type(wake) is int and 0 < wake <= total, 'missing wake process')
        levels = voice['microphoneDbfs']
        check(voice['arrayReady'] is True and isinstance(levels, list) and len(levels) == 4 and
              all(type(value) in (int, float) and -100 <= value <= 0 for value in levels),
              'no fresh four-channel report')
    integrations = get('integrations')
    for key in ('esphome', 'sendspin'):
        check(type(integrations[key]) is bool and integrations[key] is integrations[key + 'Enabled'],
              f'{key} listener disagrees with setting')
        if trial:
            check(not integrations[key], f'{key} listener enabled during trial')
    result = {'api': health['version'], 'voicePhase': voice['phase'], 'availableKiB': available, 'kwsAnonKiB': wake}
    if trial_mic is not None:
        result['trialMic'] = trial_mic
        meter = voice.get('wakeMeter')
        if trial_mic == 'closed':
            check(meter is None, 'unexpected wake meter after mute')
        else:
            check(isinstance(meter, dict) and isinstance(meter.get('capture'), dict), 'capture meter unavailable')
            stats = {key: meter['capture'][key] for key in ('periods', 'xruns', 'overBudget')}
            stats.update({key: meter[key] for key in ('captureGaps', 'droppedFrames', 'processingErrors')})
            check(all(type(value) is int and 0 <= value <= 0xffffffff for value in stats.values())
                  and stats['periods'] > 0, 'invalid capture meter')
            result['capture'] = stats
    return result


def inspect(package, running, trial=False, get=read_status, *, trial_mic=None):
    if trial_mic is not None:
        check(not trial and trial_mic in ('open', 'closed'), 'invalid trial mic stage')
        trial = True
    check(not (running and trial), 'conflicting test modes')
    # verify-speaker-os-upgrade has already checked the full package. Read its
    # small manifest without extracting any paths from the tar archive.
    with tarfile.open(package, 'r|gz') as archive:
        first = archive.next()
        check(first and first.name == 'manifest.json' and first.isfile() and first.size <= 4096, 'bad manifest')
        manifest = json.load(archive.extractfile(first))
    check(manifest['model'] == 'CMCC-S1' and manifest['format'] == 'cmcc-s1-sysupgrade-v3', 'wrong image')
    check(re.fullmatch(r'7\.3\.\d+-cmcc-s1', manifest['kernel']), 'wrong candidate kernel')
    state = get('state')
    check(state['model'] == 'CMCC-S1' and state['usbIP'] == USB_ADDRESS, 'wrong device or USB address')
    firmware = get('firmware-status')
    upgrade = firmware['upgrade']
    check(state['settingsPersistent'] is firmware['settingsPersistent'], 'inconsistent storage status')
    if trial:
        check(firmware['bootMode'] == 'ram' and firmware['partitions'] == {}, 'trial must not expose NAND')
        check(firmware['settingsPersistent'] is False and upgrade['installReady'] is False and
              upgrade['recoveryRequired'] is False, 'unexpected storage in trial')
    else:
        check(firmware['partitions'] == {'boot': 15 << 20, 'system': 98 << 20, 'data': 107 << 20}, 'unexpected NAND layout')
        check(firmware['bootMode'] == 'nand' and firmware['settingsPersistent'] is True, 'NAND / settings unavailable')
        check(upgrade['installReady'] is True and upgrade['recoveryRequired'] is False, 'check Recovery v3 or migration status')
    check(upgrade['installedVersion'] == state['version'], 'inconsistent running versions')
    check(isinstance(state['kernel'], str) and state['kernel'].startswith('Linux ') and
          firmware['kernel'] == state['kernel'], 'inconsistent kernel readings')
    result = {'model': state['model'], 'installed': state['version'], 'kernel': state['kernel'].split()[1],
              'candidate': manifest['version'], 'candidateKernel': manifest['kernel'] + ('-trial' if trial else ''),
              'bootMode': firmware['bootMode'], 'recoveryReady': upgrade['installReady']}
    if not trial:
        minimum = package.stat().st_size + (4 << 20)
        free = upgrade.get('stageFreeBytes')
        if free is not None:
            check(type(free) is int and 0 <= free <= firmware['partitions']['data'], 'invalid data free space')
        result.update(minimumStageBytes=minimum, actualStageFreeBytes=free,
                      stageSpaceReady=None if free is None else free >= minimum)
    # Do not write SSIDs, MAC addresses, member names, media, speech or credentials.
    if not running and not trial:
        session = get('session')
        check(session['auth'] in ('off', 'wifi', 'all') and session['listen'] in ('any', 'usb'), 'Web policy')
        with package.open('rb') as source:
            digest = hashlib.sha256()
            for chunk in iter(lambda: source.read(1 << 20), b''):
                digest.update(chunk)
        result.update(checkedAt=datetime.now(timezone.utc).isoformat(timespec='seconds'),
                      candidateSha256=digest.hexdigest(), webAuth=session['auth'], webListen=session['listen'])
    if running or trial:
        check(result['installed'] == manifest['version'] and result['kernel'] == result['candidateKernel'], 'candidate is not running')
        result.update(check_services(get, trial, trial_mic=trial_mic, require_keys=True))
    return result


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('package', type=Path)
    modes = parser.add_mutually_exclusive_group()
    modes.add_argument('--running', action='store_true', help='require the candidate to be running from NAND')
    modes.add_argument('--trial', action='store_true', help='check the NAND-free trial before changing controls')
    modes.add_argument('--trial-mic', choices=('open', 'closed'), help='read back the manually selected trial mic state')
    args = parser.parse_args()
    try:
        print(json.dumps(inspect(args.package, args.running, args.trial, trial_mic=args.trial_mic), indent=2))
    except (OSError, ValueError, KeyError, TypeError, IndexError, http.client.HTTPException, tarfile.TarError) as error:
        sys.exit(f'S1 USB check failed: {error}')
