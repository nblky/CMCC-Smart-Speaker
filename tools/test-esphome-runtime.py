"""Run a compiled CMCC ARM64 satellite against aioesphomeapi in isolation."""

import argparse
import asyncio
import json
import os
from pathlib import Path
from uuid import uuid4

from aioesphomeapi import APIClient
from aioesphomeapi.model import (
    APIVersion, EntityCategory, MediaPlayerCommand, MediaPlayerEntityState,
    MediaPlayerInfo, MediaPlayerState, NumberState, SwitchState, TextSensorInfo, TextSensorState,
    VoiceAssistantEventType as Event, VoiceAssistantExternalWakeWord,
    VoiceAssistantTimerEventType as Timer,
)

TOOLS = Path(__file__).resolve().parent
WAKE = """
import socket
s = socket.socket(socket.AF_UNIX, socket.SOCK_DGRAM)
s.sendto(b'CMCC_WAKE', '/tmp/lva-control.sock')
"""
SNAPSHOT = """
from pathlib import Path
import sys
status = Path('/run/cmcc-ha-board.json')
if sys.argv[1] == 'null':
    status.unlink()
else:
    tmp = status.with_suffix('.new')
    tmp.write_text(sys.argv[1])
    tmp.replace(status)
"""


async def fixture(container, code, *args):
    proc = await asyncio.create_subprocess_exec('docker', 'exec', container, 'python3', '-c', code, *args)
    assert await proc.wait() == 0


async def check_board(container, entities, states):
    keys = {e.object_id: e.key for e in entities}

    def readings():
        switch = states[keys['speaker_bluetooth']]
        level = states[keys['ring_brightness']]
        assert isinstance(switch, SwitchState) and isinstance(level, NumberState)
        return (None if switch.missing_state else switch.state,
                None if level.missing_state else level.state)

    assert readings() == (None, None), readings()
    for snapshot, expected in [
        ({'speaker_bluetooth': False, 'ring_brightness': 0}, (False, 0)),
        ({'speaker_bluetooth': True, 'ring_brightness': 42}, (True, 42)),
        ({'speaker_bluetooth': 'invalid', 'ring_brightness': 101}, (None, None)),
        ({'speaker_bluetooth': True, 'ring_brightness': 100}, (True, 100)),
        (None, (None, None)),
    ]:
        await fixture(container, SNAPSHOT, json.dumps(snapshot))
        for _ in range(60):
            if readings() == expected:
                break
            await asyncio.sleep(.05)
        assert readings() == expected, (snapshot, readings())


KWS_PROBE = '''
from pathlib import Path
import os, signal, time
def helpers():
    found = []
    for path in Path('/proc').glob('[0-9]*/cmdline'):
        try:
            args = path.read_bytes().split(b'\\x00')
        except ProcessLookupError:
            continue
        except FileNotFoundError:
            continue
        if b'/kws/usr/bin/cmcc-kws' in args:
            found.append(int(path.parent.name))
    return found
def ready():
    return Path('/tmp/voice.log').read_text(errors='replace').count(' ready (16 kHz, 1 stream)')
'''


async def check_primary_meter(container, *, hits=0):
    # Read the same WAK4 datagrams as the Go gateway. Discard PCM and keep
    # only the primary frame count between probes in this isolated container.
    await fixture(container, '''
from pathlib import Path
import socket, struct, sys, time
address = Path('/run/cmcc-ha-data/array.sock')
marker = Path('/tmp/last-confirmed')
previous = int(marker.read_text()) if marker.exists() else 0
expected = int(sys.argv[1])
with socket.socket(socket.AF_UNIX, socket.SOCK_DGRAM) as meter:
    meter.bind(str(address))
    try:
        deadline = time.monotonic() + 4
        received = 0
        while True:
            remaining = deadline - time.monotonic()
            assert remaining > 0, ('no WAK4 progress', previous, expected, received)
            meter.settimeout(remaining)
            try:
                packet = meter.recv(157)
            except TimeoutError:
                raise AssertionError(('no WAK4 progress', previous, expected, received)) from None
            if len(packet) != 156 or packet[:4] != b'WAK4':
                continue
            received += 1
            frames, seen, _, *beams = struct.unpack_from('<15I', packet, 23 * 4)
            assert frames >= previous and frames % 64 == 0 and not any(beams)
            assert seen <= expected, ('unexpected acoustic wake', seen, expected)
            if seen == expected and (frames > previous or expected > 0):
                marker.write_text(str(frames))
                break
    finally:
        address.unlink()
''', str(hits))


async def restart_kws(container):
    # Only the injected helper in the isolated fixture is a valid fault target.
    await fixture(container, KWS_PROBE + '''
assert ready() == 1
old, = helpers()
os.kill(old, signal.SIGKILL)
for _ in range(150):
    if ready() >= 2:
        break
    time.sleep(.1)
assert ready() == 2, Path('/tmp/voice.log').read_text(errors='replace')[-1200:]
new, = helpers()
assert new != old and not Path(f'/proc/{old}').exists()
''')


async def check_mic(client, container, key, states, starts, detections):
    async def command(muted, expected):
        # Require a fresh acknowledgement, even for an unsuccessful unmute.
        states.pop(key, None)
        client.switch_command(key, muted)
        await client.device_capabilities()
        assert isinstance(states.get(key), SwitchState) and states[key].state == expected, states.get(key)

    assert not states[key].state and starts.empty()
    before = len(detections)
    for attempt, fault in enumerate(('mixer-locked', 'gateway-down', 'stuck-gate', 'invalid-reply')):
        await fixture(container, KWS_PROBE + '''
import sys
pid, = helpers()
Path('/tmp/old-kws').write_text(str(pid))
Path('/tmp/mic-commands').write_text('')
if sys.argv[1] == 'gateway-down':
    Path('/run/cmcc-media-volume.sock').rename('/tmp/gateway-down')
else:
    Path('/tmp', sys.argv[1]).touch()
''', fault)
        await command(True, True)
        await fixture(container, KWS_PROBE + '''
old = Path('/proc', Path('/tmp/old-kws').read_text())
for _ in range(60):
    if not old.exists() and not helpers(): break
    time.sleep(.05)
assert not old.exists() and not helpers()
assert Path('/tmp/mic-commands').read_text().splitlines() == ([] if Path('/tmp/gateway-down').exists() else ['1'])
Path('/tmp/detect').touch()
# The synthetic input is paced. Wait for all samples and at least two GPIO polls.
time.sleep(Path('/samples/positive.pcm').stat().st_size / 32000 + .6)
assert not Path('/tmp/detect').exists() and not helpers()
''')
        assert starts.empty() and len(detections) == before and states[key].state
        await command(False, True)
        await asyncio.sleep(.7)
        assert states[key].state and starts.empty() and len(detections) == before
        config = await client.get_voice_assistant_configuration(3, [])
        assert config.active_wake_words == ['hemiaohemiao']
        await fixture(container, KWS_PROBE + '''
import sys
assert not helpers() and ready() == int(sys.argv[2])
commands = Path('/tmp/mic-commands')
fault = Path('/tmp', sys.argv[1])
if sys.argv[1] == 'gateway-down':
    assert not commands.read_text()
    fault.rename('/run/cmcc-media-volume.sock')
else:
    assert commands.read_text().splitlines() == ['1', '0']
    fault.unlink()
commands.write_text('')
''', fault, str(2 + attempt))
        await command(False, False)
        await fixture(container, KWS_PROBE + '''
import sys
expected = int(sys.argv[1])
for _ in range(100):
    if ready() >= expected: break
    time.sleep(.05)
time.sleep(.6)
assert ready() == expected and len(helpers()) == 1
assert not Path('/run/cmcc-mic-muted').exists()
assert Path('/tmp/mic-commands').read_text().splitlines() == ['0']
''', str(3 + attempt))
        assert starts.empty() and len(detections) == before and not states[key].state
    print('PASS: ESPHome mic gate, failed mute and unmute, muted PCM ignored, one helper on resume')


async def check_ha_speech(client, container, entities, states):
    select, = (e for e in entities if e.object_id == 'speech_processing')
    rate, = (e for e in entities if e.object_id == 'speech_rate')
    assert (select.key, rate.key) == (10, 11) and select.options == ['Home Assistant']

    async def confirmed():
        for _ in range(60):
            if select.key in states and rate.key in states:
                assert states[select.key].state == 'Home Assistant' and states[rate.key].missing_state
                return
            await asyncio.sleep(.05)
        raise AssertionError('missing speech backend or rate feedback')

    await confirmed()
    for key in (select.key, rate.key):
        states.pop(key)
    client.select_command(select.key, '3R Speaker')
    client.number_command(rate.key, 210)
    await confirmed()
    await fixture(container, """
import json
from pathlib import Path
prefs = json.loads(Path('/data/conf/preferences.json').read_text())
assert prefs['voice_backend'] == 'local' and prefs['tts_rate'] == 155
assert not Path('/data/models/stt').exists()
""")
    print('PASS: HA speech only, old local preference preserved, no local model or rate change')


async def check_media(client, container, key, states):
    async def confirmed(level, muted):
        for _ in range(60):
            state = states.get(key)
            if state and abs(state.volume - level / 100) < .001 and state.muted == muted:
                return
            await asyncio.sleep(.05)
        raise AssertionError((level, muted, states.get(key)))

    # A delayed board response must not result in optimistic HA volume or
    # a new request when the confirmed state is finally published.
    await fixture(container, """
import socket
from pathlib import Path
Path('/tmp/withhold-volume').touch()
socket.socket(socket.AF_UNIX, socket.SOCK_DGRAM).sendto(b'CMCC_VOLUME_STATE:33,33', '/tmp/lva-control.sock')
""")
    await confirmed(33, False)
    client.media_player_command(key, volume=.27)
    await client.device_capabilities()
    await asyncio.sleep(.15)
    assert abs(states[key].volume - .33) < .001
    await fixture(container, """
import socket
from pathlib import Path
assert Path('/tmp/media-commands').read_bytes() == b'L1EV' + bytes([27])
Path('/tmp/withhold-volume').unlink()
socket.socket(socket.AF_UNIX, socket.SOCK_DGRAM).sendto(b'CMCC_VOLUME_STATE:27,27', '/tmp/lva-control.sock')
""")
    await confirmed(27, False)
    client.media_player_command(key, command=MediaPlayerCommand.MUTE)
    await confirmed(0, True)
    client.media_player_command(key, command=MediaPlayerCommand.UNMUTE)
    await confirmed(27, False)
    await fixture(container, "from pathlib import Path; Path('/tmp/mixer-locked').touch()")
    client.media_player_command(key, volume=.90)
    await client.device_capabilities()
    await asyncio.sleep(.2)
    await confirmed(27, False)
    await fixture(container, """
from pathlib import Path
Path('/tmp/mixer-locked').unlink()
expected = b'L1EV'+bytes([27])+b'L1EM'+bytes([1])+b'L1EM'+bytes([0])+b'L1EV'+bytes([90])
assert Path('/tmp/media-commands').read_bytes() == expected
""")
    print('PASS: ESPHome board volume, mute, restore, failed write, no optimistic update or echo')

    async def report(code, expect):
        await fixture(container, f"""
import socket
socket.socket(socket.AF_UNIX, socket.SOCK_DGRAM).sendto(b'CMCC_TRANSPORT:{code}', '/tmp/lva-control.sock')
""")
        for _ in range(40):
            if states[key].state == expect:
                return
            await asyncio.sleep(.05)
        raise AssertionError((code, states[key]))

    expected = bytearray()
    for source in (1, 2, 3):
        await report(source, MediaPlayerState.PLAYING)
        client.media_player_command(key, command=MediaPlayerCommand.PAUSE)
        await client.device_capabilities()
        assert states[key].state == MediaPlayerState.PLAYING
        await report(source + 4, MediaPlayerState.PAUSED)
        client.media_player_command(key, command=MediaPlayerCommand.PLAY)
        await client.device_capabilities()
        assert states[key].state == MediaPlayerState.PAUSED
        expected.extend((source, ord('P'), source + 4, ord('R')))
    await report(0, MediaPlayerState.IDLE)
    client.media_player_command(key, command=MediaPlayerCommand.VOLUME_DOWN)
    await client.device_capabilities()
    await asyncio.sleep(.4)
    client.media_player_command(key, command=MediaPlayerCommand.VOLUME_UP)
    await client.device_capabilities()
    expected.extend((0, ord('D'), 0, ord('U')))
    await asyncio.sleep(.15)
    await fixture(container, f"""
from pathlib import Path
seen = Path('/tmp/transport-commands').read_bytes()
assert seen == bytes.fromhex('{expected.hex()}'), seen
""")
    print('PASS: AirPlay/DLNA/BT state, directed pause and resume, volume steps, no optimistic echo')


async def check(client, board, container, household, sherpa):
    await client.connect(login=True)
    assert client.api_version == APIVersion(1, 20)
    info, entities, _ = await client.device_info_and_list_entities()
    caps = await client.device_capabilities()
    assert info.model == board.upper() and info.project_name == 'CMCC.' + info.model
    assert info.manufacturer == 'CMCC' and info.project_version == 'test-2026.12'
    assert info.webserver_port == 80 and info.esphome_version == '2026.12.1'
    assert caps.voice_assistant.feature_flags == 61 and not caps.sendspin.feature_flags
    assert len(caps.sendspin.client_id) == 43
    assert len({e.key for e in entities}) == len(entities) == 36, [e.object_id for e in entities]
    keys = {e.object_id:e.key for e in entities}
    assert not any(k.endswith('_sensitivity') for k in keys)
    assert {'fast_endpoint','night_light','room_calibrate','current_speaker','voice_progress','voice_delete'} <= keys.keys()
    members, = (e for e in entities if e.object_id == 'voice_member')
    assert members.options == [f'成员{i}' for i in range(1,9)]
    media, = (e for e in entities if isinstance(e, MediaPlayerInfo))
    wifi = {e.object_id: e for e in entities if isinstance(e, TextSensorInfo)}
    ip, ssid = wifi['wifi_ip_address'], wifi['wifi_ssid']
    assert ip.entity_category == ssid.entity_category == EntityCategory.DIAGNOSTIC
    assert not ip.disabled_by_default and not ssid.disabled_by_default
    states = {}
    client.subscribe_home_assistant_states_and_services(
        lambda s: states.update({s.key: s}), lambda *_: None, lambda *_: None)
    starts = asyncio.Queue()
    detections = []
    if sherpa:
        await check_ha_speech(client, container, entities, states)
        # The normal four-argument callback omits wake_word_id. Check the wire
        # message separately without requesting a pre-roll recording.
        from aioesphomeapi.api_pb2 import VoiceAssistantRequest
        def observe(request):
            if request.start:
                detections.append((request.wake_word_phrase, request.wake_word_id))
        remove_observer = client._get_connection().add_message_callback(observe, (VoiceAssistantRequest,))

    async def start(conversation_id, flags, settings, phrase):
        await starts.put(conversation_id)
        return 0

    async def ignore(*args):
        pass

    unsubscribe = client.subscribe_voice_assistant(
        handle_start=start, handle_stop=ignore, handle_audio=ignore)
    external = VoiceAssistantExternalWakeWord('other', '其他唤醒词', ['zh'], 'micro', 1, '00', 'https://invalid.example')
    for attempt in (None, ['other'], []):
        if attempt is not None:
            await client.set_voice_assistant_configuration(attempt)
        config = await client.get_voice_assistant_configuration(3, [external])
        assert config.active_wake_words == ['hemiaohemiao'] and config.max_active_wake_words == 1
        word, = config.available_wake_words
        assert word.id == 'hemiaohemiao' and word.wake_word == '和苗和苗'
    await fixture(container, WAKE)
    assert await asyncio.wait_for(starts.get(), 4) == ''
    send = client.send_voice_assistant_event
    send(Event.VOICE_ASSISTANT_RUN_START, {})
    send(Event.VOICE_ASSISTANT_STT_END, {})
    send(Event.VOICE_ASSISTANT_INTENT_END, {'continue_conversation': '1', 'conversation_id': 'cmcc-test'})
    send(Event.VOICE_ASSISTANT_RUN_END, {})
    assert await asyncio.wait_for(starts.get(), 4) == 'cmcc-test'
    send(Event.VOICE_ASSISTANT_RUN_START, {})
    send(Event.VOICE_ASSISTANT_INTENT_END, {'continue_conversation': '0'})
    send(Event.VOICE_ASSISTANT_RUN_END, {})
    client.select_command(keys['reply_mode'], '始终轻声')
    client.select_command(keys['night_light'], '开启')
    await client.device_capabilities()
    if sherpa:
        await check_media(client, container, media.key, states)
        await check_primary_meter(container)
        await restart_kws(container)
        await check_primary_meter(container)
        await check_mic(client, container, keys['mute'], states, starts, detections)
        await check_primary_meter(container)
        await client.device_capabilities()
    await fixture(container, WAKE)
    assert await asyncio.wait_for(starts.get(), 4) == ''
    send(Event.VOICE_ASSISTANT_RUN_START, {})
    send(Event.VOICE_ASSISTANT_STT_END, {})
    send(Event.VOICE_ASSISTANT_TTS_END, {'url':'file:///tmp/test.wav'})
    send(Event.VOICE_ASSISTANT_RUN_END, {})
    await client.device_capabilities()
    await fixture(container, '''
from pathlib import Path
assert Path('/run/cmcc-ha/quiet').exists() and Path('/run/cmcc-ha/night').exists()
Path('/tmp/detect').touch()
''')
    assert await asyncio.wait_for(starts.get(), 4) == ''
    if sherpa:
        assert detections[-1] == ('和苗和苗', 'hemiaohemiao'), detections
        await check_primary_meter(container, hits=1)
        assert starts.empty() and detections.count(('和苗和苗', 'hemiaohemiao')) == 1, detections
        remove_observer()
        print('PASS: WAK4 primary progress after restart and unmute, one acoustic hit, no beam hits')
        print('PASS: sherpa restart, single helper, acoustic barge-in and ESPHome wake_word_id')
    send(Event.VOICE_ASSISTANT_RUN_END, {})  # stale end before the new start
    send(Event.VOICE_ASSISTANT_RUN_START, {})
    send(Event.VOICE_ASSISTANT_STT_END, {})
    send(Event.VOICE_ASSISTANT_INTENT_END, {'conversation_id':'new-turn','continue_conversation':'1'})
    send(Event.VOICE_ASSISTANT_RUN_END, {})
    assert await asyncio.wait_for(starts.get(), 4) == 'new-turn'
    send(Event.VOICE_ASSISTANT_RUN_START, {})
    send(Event.VOICE_ASSISTANT_TTS_END, {})  # must not replay old URL
    send(Event.VOICE_ASSISTANT_RUN_END, {})
    await client.device_capabilities()
    await fixture(container, '''
from pathlib import Path
import json
assert not Path('/run/cmcc-ha/quiet').exists()
assert json.loads(Path('/data/conf/preferences.json').read_text())['active_wake_words'] == ['hemiaohemiao']
''')
    for key in (ip.key, ssid.key):
        assert isinstance(states[key], TextSensorState)
        assert states[key].missing_state == (board == 'cmcc-sl1')
    if board == 'cmcc-s1':
        assert states[ip.key].state == '192.0.2.5' and states[ssid.key].state == '\u5bb6 5G'

    result = await client.send_voice_assistant_announcement_await_response('file:///tmp/brief.wav', 4)
    assert result.success
    client.send_voice_assistant_timer_event(Timer.VOICE_ASSISTANT_TIMER_FINISHED, 'test', 'test', 1, 0, False)
    await client.device_capabilities()
    await fixture(container, "from pathlib import Path; assert Path('/run/cmcc-ha-data/voice-state').read_text() == 'speaking'")
    client.send_voice_assistant_timer_event(Timer.VOICE_ASSISTANT_TIMER_CANCELLED, 'test', 'test', 1, 0, False)
    await client.device_capabilities()
    if household:
        async def expect(text, field='voice_progress'):
            for _ in range(60):
                value = states[keys[field]].state
                if text in value:
                    return
                await asyncio.sleep(.05)
            raise AssertionError((field, text, value))

        client.select_command(keys['voice_member'], '成员8')
        client.button_command(keys['voice_enroll'])
        await expect('录入成员8')
        await fixture(container, WAKE)
        await expect('0/3')
        for progress in ('1/3', '2/3', '成员8已录入', None):
            await fixture(container, '''
from pathlib import Path
from time import sleep
Path('/tmp/tone').touch()
sleep(1.3)
Path('/tmp/detect').touch()
Path('/tmp/tone').unlink()
''')
            if progress:
                await expect(progress)
                assert starts.empty()
        assert await asyncio.wait_for(starts.get(), 4) == ''
        await expect('成员8', 'current_speaker')
        send(Event.VOICE_ASSISTANT_RUN_START, {})
        send(Event.VOICE_ASSISTANT_RUN_END, {})
        client.button_command(keys['voice_delete'])
        await expect('删除成员8')
        await fixture(container, WAKE)
        await expect('成员8已删除')
        await expect('未知', 'current_speaker')
        print('PASS: synthetic speaker enrollment, identification and deletion')

    client.media_player_command(media.key, media_url='file:///tmp/test.wav')
    for _ in range(60):
        if states[media.key].state == MediaPlayerState.PLAYING:
            break
        await asyncio.sleep(.05)
    assert isinstance(states[media.key], MediaPlayerEntityState)
    assert states[media.key].state == MediaPlayerState.PLAYING
    unsubscribe()
    await client.device_capabilities()  # Wait until the unsubscribe has been processed.
    await asyncio.sleep(.5)
    assert states[media.key].state == MediaPlayerState.PLAYING
    client.media_player_command(media.key, command=MediaPlayerCommand.STOP)
    await check_board(container, entities, states)
    await client.disconnect()
    print(f'PASS {board}: {len(entities)} entities, barge-in, quiet reply, follow-up, Wi-Fi, music, missing states')


async def check_local_command(client, container, code):
    from aioesphomeapi.api_pb2 import VoiceAssistantRequest, VoiceAssistantAudio
    await client.connect(login=True)
    await client.device_info_and_list_entities()
    messages = []
    async def ignore(*args):
        pass
    async def start(*args):
        return 0
    client._get_connection().add_message_callback(messages.append, (VoiceAssistantRequest, VoiceAssistantAudio))
    client.subscribe_voice_assistant(handle_start=start, handle_stop=ignore, handle_audio=ignore)
    await client.device_capabilities()
    await fixture(container, """
from pathlib import Path
import sys, time
log = Path('/tmp/command-events')
Path('/tmp/detect').touch()
for _ in range(140):
    if log.stat().st_size >= 9:
        break
    time.sleep(.05)
time.sleep(.3)
events = log.read_bytes()
assert events == ('V1' + sys.argv[1]).encode() * 3, events
""", code)
    await client.device_capabilities()
    assert not messages, 'local command reached HA'
    await client.disconnect()
    print(f'PASS: chime enabled, command {code} once each with ESPHome off, on without HA and subscribed, no HA audio')


async def main(board, binary, household, kws, sample, code=None):
    name = 'cmcc-api-' + uuid4().hex
    volume = f'cmcc-speaker-{board.removeprefix("cmcc-")}-arm64'
    env = TOOLS.parent / 'boards' / board / 'rootfs-overlay/etc/default/cmcc-web'
    mounts = []
    if kws:
        volume = os.environ.get('SOS_VOLUME', 'cmcc-speaker-os-s1')
        kws = kws.resolve(strict=True)
        mounts = ['-v', f'{kws}:/kws:ro',
                  '-v', f'{kws}/usr/share/cmcc-kws:/usr/share/cmcc-kws:ro',
                  '-v', f'{sample.resolve(strict=True)}:/samples/positive.pcm:ro']
        if code:
            mounts += ['-e', f'CMCC_TEST_COMMAND={code}']

    async def pipe(reader, writer):
        try:
            while data := await reader.read(65536):
                writer.write(data)
                await writer.drain()
        finally:
            writer.close()

    async def bridge(reader, writer):
        await asyncio.gather(pipe(reader, proc.stdin), pipe(proc.stdout, writer))

    proc = await asyncio.create_subprocess_exec(
        'docker', 'run', '-i', '--rm', '--name', name, '--network', 'none', '--platform', 'linux/arm64',
        '-v', f'{volume}:/build:ro', '-v', f'{binary.resolve(strict=True)}:/voice:ro',
        '-v', f'{env}:/board.env:ro', '-v', f'{TOOLS}/test-esphome-runtime.sh:/fixture.sh:ro',
        *mounts,
        *(['-v', f'{household.resolve(strict=True)}:/household.test:ro'] if household else []),
        'cmcc-speaker-buildroot:local', 'bash', '/fixture.sh', board,
        stdin=asyncio.subprocess.PIPE, stdout=asyncio.subprocess.PIPE)
    try:
        async with await asyncio.start_server(bridge, '127.0.0.1', 0) as server:
            client = APIClient('127.0.0.1', server.sockets[0].getsockname()[1], provide_time=False)
            test = check_local_command(client, name, code) if code else check(client, board, name, household, bool(kws))
            await asyncio.wait_for(test, 65)
    finally:
        proc.stdin.close()
        try:
            await asyncio.wait_for(proc.wait(), 3)
        except asyncio.TimeoutError:
            cleanup = await asyncio.create_subprocess_exec('docker','stop','-t','1',name,stdout=asyncio.subprocess.DEVNULL)
            await cleanup.wait()
            await proc.wait()


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('board', choices=('cmcc-s1', 'cmcc-sl1'))
    parser.add_argument('binary', type=Path)
    parser.add_argument('--household', type=Path, help='Linux arm64 webui go test -c binary')
    parser.add_argument('--kws', type=Path, help='Speaker OS KWS staging directory')
    parser.add_argument('--sample', type=Path, help='16 kHz mono raw S16LE wake phrase')
    parser.add_argument('--command-clip', '--pause', type=Path, help='synthetic 16 kHz S16LE local command after wake')
    parser.add_argument('--command-code', choices=list('PRSMUDANBC'), default='P')
    parser.add_argument('--gap-ms', type=int, default=400)
    args = parser.parse_args()
    if bool(args.kws) != bool(args.sample) or (args.kws and args.board != 'cmcc-s1'):
        parser.error('Use --kws and --sample together for cmcc-s1')
    if args.command_clip:
        if not args.kws or args.household or not 0 <= args.gap_ms <= 2000:
            parser.error('--command-clip requires S1 KWS, no household fixture and 0–2000 ms gap')
        from tempfile import TemporaryDirectory
        with TemporaryDirectory() as tmp:
            clip = Path(tmp) / 'wake-command.pcm'
            clip.write_bytes(args.sample.read_bytes() + bytes(args.gap_ms * 32) + args.command_clip.read_bytes())
            asyncio.run(main(args.board, args.binary, None, args.kws, clip, code=args.command_code))
    else:
        asyncio.run(main(args.board, args.binary, args.household, args.kws, args.sample))
