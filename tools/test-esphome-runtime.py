"""Run a compiled CMCC ARM64 satellite against aioesphomeapi in isolation."""

import argparse
import asyncio
import json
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


async def check(client, board, container, household):
    await client.connect(login=True)
    assert client.api_version == APIVersion(1, 20)
    info, entities, _ = await client.device_info_and_list_entities()
    caps = await client.device_capabilities()
    assert info.model == board.upper() and info.project_name == 'CMCC.' + info.model
    assert info.manufacturer == 'CMCC' and info.project_version == 'test-2026.12'
    assert info.webserver_port == 80 and info.esphome_version == '2026.12.0b3'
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
    print(f'PASS {board}: {len(entities)} entities, factory only, barge-in, quiet reply, follow-up, Wi-Fi, music, missing states')


async def main(board, binary, household):
    name = 'cmcc-api-' + uuid4().hex
    volume = f'cmcc-speaker-{board.removeprefix("cmcc-")}-arm64'
    env = TOOLS.parent / 'boards' / board / 'rootfs-overlay/etc/default/cmcc-web'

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
        *(['-v', f'{household.resolve(strict=True)}:/household.test:ro'] if household else []),
        'cmcc-speaker-buildroot:local', 'bash', '/fixture.sh', board,
        stdin=asyncio.subprocess.PIPE, stdout=asyncio.subprocess.PIPE)
    try:
        async with await asyncio.start_server(bridge, '127.0.0.1', 0) as server:
            client = APIClient('127.0.0.1', server.sockets[0].getsockname()[1], provide_time=False)
            await asyncio.wait_for(check(client, board, name, household), 45)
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
    args = parser.parse_args()
    asyncio.run(main(args.board, args.binary, args.household))
