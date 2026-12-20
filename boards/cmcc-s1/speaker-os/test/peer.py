#!/usr/bin/env python3
# SPDX-License-Identifier: GPL-2.0-only
"""Connect real protocol peers to the shipped S1 services in a NIC-less QEMU guest."""
import argparse
import asyncio
from contextlib import asynccontextmanager
import hashlib
from importlib.metadata import version
import json
import logging
from pathlib import Path
import re
import tempfile

from usb import check, check_services
from verify import overlay

PROTOCOLS = {'esphome': ('aioesphomeapi', '46.35.1'), 'sendspin': ('aiosendspin', '14.0.0')}
PROGRAMS = ('/usr/bin/cmcc-web', '/usr/bin/cmcc-sserverd', '/usr/bin/linux-voice-assistant-cpp')
LOGS = {f'{prefix}peer-{p}.log' for p in PROTOCOLS for prefix in ('', 'run-')}


async def wait_state(read, expected):
    for _ in range(100):
        state = read()
        if state == expected:
            return state
        await asyncio.sleep(.05)
    raise ValueError(f'peer state {read()} instead of {expected}')


@asynccontextmanager
async def sendspin(channel):
    from aiohttp import ClientSession, UnixConnector
    from aiosendspin.noise.keys import Identity
    from aiosendspin.noise.trust_store import InMemoryServerPairingStore
    from aiosendspin.server import SendspinServer

    # Every connection, including reconnects, is bound to the QEMU Unix socket.
    async with ClientSession(connector=UnixConnector(path=str(channel))) as session:
        server = SendspinServer(asyncio.get_running_loop(), Identity.generate(), 'CMCC QEMU', session,
                                pairing_store=InMemoryServerPairingStore())
        try:
            await server.connect_to_client_and_wait('ws://localhost:8928/sendspin')
            await wait_state(lambda: len(server.connected_clients), 1)
            client, = server.connected_clients
            check(client.connection_security is not None and not client.active_role_ids, 'unexpected initial approval')
            await server.approve_unpaired(client.client_id)
            await wait_state(lambda: 'player@v1' in client.active_role_ids, True)
            player = client.role('player@v1')
            yield player.set_volume, player.set_mute, lambda: (player.volume, player.muted), 'player@v1'
        finally:
            await server.close()


async def pipe(reader, writer):
    try:
        while data := await reader.read(4096):
            writer.write(data)
            await writer.drain()
    finally:
        writer.close()


@asynccontextmanager
async def esphome(channel):
    from aioesphomeapi import APIClient
    from aioesphomeapi.model import APIVersion, MediaPlayerCommand, MediaPlayerInfo

    async def relay(reader, writer):
        listener.close()
        rx, tx = await asyncio.open_unix_connection(channel)
        await asyncio.gather(pipe(reader, tx), pipe(rx, writer))

    async with await asyncio.start_server(relay, '127.0.0.1', 0) as listener:
        client = APIClient('127.0.0.1', listener.sockets[0].getsockname()[1], provide_time=False)
        await client.connect(login=True)
        try:
            info, entities, _ = await client.device_info_and_list_entities()
            check(client.api_version == APIVersion(1, 20) and info.esphome_version == '2026.12.1'
                  and info.model == 'CMCC-S1' and len(entities) == 36, 'unexpected S1 ESPHome profile')
            media, = (e for e in entities if isinstance(e, MediaPlayerInfo))
            states = {}
            client.subscribe_home_assistant_states_and_services(
                lambda s: states.update({s.key: s}), lambda *_: None, lambda *_: None)

            def read():
                state = states.get(media.key)
                return None if state is None else (round(state.volume * 100), state.muted)

            def mute(enabled):
                cmd = MediaPlayerCommand.MUTE if enabled else MediaPlayerCommand.UNMUTE
                client.media_player_command(media.key, command=cmd)

            yield lambda value: client.media_player_command(media.key, volume=value / 100), mute, read, \
                f'{info.esphome_version} API 1.20 / {len(entities)} entities'
        finally:
            await client.disconnect()


def evidence(text, protocol, record=None):
    cmdline, = re.findall(r'Kernel command line: (.+)', text)
    check(protocol in PROTOCOLS and re.findall(r'\bcmcc_peer=(\S+)', cmdline) == [protocol]
          and re.findall(r'\bcmcc_test=(\S+)', cmdline) == ['trial'] and 'K/229376K available' in text,
          'wrong protocol guest')
    check(text.splitlines().count('CMCC_S1_OS_OK') == 1 and 'Kernel panic' not in text and 'oom-kill:' not in text,
          'peer guest did not finish')
    rows = re.findall(r'^S1-GUEST-API (\S+) (.+)$', text, re.M)
    initial = {key: json.loads(body) for key, body in rows}
    check(len(rows) == len(initial) == 10, 'missing or duplicate initial snapshot')
    check_services(initial.__getitem__, True)
    check(not initial['integrations']['esphome'] and not initial['integrations']['sendspin'], 'listener on at boot')
    status = initial['firmware-status']
    check(status['bootMode'] == 'ram' and status['partitions'] == {} and status['settingsPersistent'] is False
          and status['upgrade']['installReady'] is False, 'not a non-persistent trial')
    runtime = initial['v1/device/runtime']
    check(re.findall(r'Linux version (\S+) ', text) == [runtime['kernel']] and runtime['kernel'].endswith('-virt'),
          'guest kernel mismatch')
    hashes = re.findall(r'^([a-f0-9]{64})  (/usr/\S+)$', text, re.M)
    check(tuple(name for _, name in hashes) == PROGRAMS, 'missing or duplicate guest digest')
    if record is not None:
        candidate = record['candidate']
        check(runtime['firmware'] == candidate['version'] and runtime['kernel'] == candidate['kernel'] + '-virt'
              and runtime['version'] == record['rust'], 'peer guest version mismatch')
        check(all(record['installed'][name] == sha for sha, name in hashes), 'peer guest binary mismatch')
    markers = [line[8:] for line in text.splitlines() if line.startswith('S1-PEER ')]
    check(markers[:2] in (['ready', 'connected'], ['connected', 'ready']) and
          markers[2:10] == ['stereo 27', 'stereo 0', 'stereo 27', 'stereo 53', 'locked', 'rejected', 'stereo 41', 'local 33']
          and len(markers) == 12 and markers[10].startswith('events ') and markers[-1] == protocol + ' complete'
          and text.index('CMCC_S1_OS_OK') > text.index('S1-PEER ' + markers[-1]), 'incomplete peer control sequence')
    trace = json.loads(markers[10][7:])
    boot = initial['v1/audio/events']['events']
    expected = [('tr-volume', 0, 33, False), (protocol, 33, 27, False), (protocol, 27, 0, False),
                (protocol, 0, 27, False), (protocol, 27, 53, False), (protocol, 53, 53, True),
                (protocol, 53, 41, False), ('tr-volume', 41, 33, False)]
    events = trace['events']
    check(trace.keys() == {'events', 'truncated'} and trace['truncated'] is False and isinstance(events, list)
          and events[:len(boot)] == boot and len(events) == len(boot) + len(expected), 'unexpected peer event count')
    for event, (source, before, after, failed) in zip(events[len(boot):], expected):
        check(isinstance(event, dict) and event.keys() == {'atMs', 'source', 'before', 'after', 'failed'}
              and event['source'] == source and event['failed'] is failed and type(event['before']) is int
              and type(event['after']) is int and (event['before'], event['after']) == (before, after),
              'unexpected peer source, result or volume')
    times = [e['atMs'] for e in events]
    check(all(type(t) is int and t >= 0 for t in times) and times == sorted(times), 'invalid peer event time')
    return runtime['firmware']


def result(protocol, firmware, guest, profile, states):
    library, release = PROTOCOLS[protocol]
    expected = [(33, False), (27, False), (27 if protocol == 'sendspin' else 0, True), (27, False),
                (53, False), (53, False), (41, False), (33, False)]
    check(profile == ('player@v1' if protocol == 'sendspin' else '2026.12.1 API 1.20 / 36 entities')
          and json.dumps(states) == json.dumps(expected), 'wrong peer profile or feedback')
    return dict(firmware=firmware, protocol=protocol, library=library, version=release, profile=profile,
                feedback=states, rejected=91, guestSha256=hashlib.sha256(guest).hexdigest())


def summarize(logs, record):
    peers = {}
    for protocol in PROTOCOLS:
        raw = (logs / f'peer-{protocol}.log').read_bytes()
        firmware = evidence(raw.decode().replace('\r\n', '\n'), protocol, record)
        lines = (logs / f'run-peer-{protocol}.log').read_text().splitlines()
        check(len(lines) == 1 and lines[0].startswith('PASS S1-PEER '), 'missing or unexpected host output')
        host = json.loads(lines[0].removeprefix('PASS S1-PEER '))
        expected = result(protocol, firmware, raw, host['profile'], host['feedback'])
        check(json.dumps(host, sort_keys=True) == json.dumps(expected, sort_keys=True), 'wrong peer or stale guest log')
        peers[protocol] = host
    return peers


async def run(out, protocol, channel):
    library, release = PROTOCOLS[protocol]
    check(version(library) == release, f'expected {library}=={release}')
    label = 'peer-' + protocol
    log = out / 'virt' / (label + '.log')
    initrd = overlay(out, 'trial', label, None, None)
    cmdline = f'console=ttyAMA0 rdinit=/init rootfstype=ramfs panic=-1 cmcc_test=trial snd_dummy.id=CMCCS1 cmcc_peer={protocol}'
    with log.open('wb') as stream:
        proc = await asyncio.create_subprocess_exec(
            'qemu-system-aarch64', '-M', 'virt', '-cpu', 'cortex-a53', '-smp', '4', '-m', '224M', '-nic', 'none',
            '-monitor', 'none', '-display', 'none', '-serial', 'stdio', '-serial', f'unix:{channel},server=on,wait=off',
            '-no-reboot', '-kernel', out / 'virt/Image', '-initrd', initrd, '-append', cmdline,
            stdin=asyncio.subprocess.DEVNULL, stdout=stream, stderr=asyncio.subprocess.STDOUT)
        cursor = 0

        async def marker(expected):
            nonlocal cursor
            for _ in range(900):
                text = log.read_text(errors='replace')
                token = f'S1-PEER {expected}\n'
                if (index := text.find(token, cursor)) >= 0:
                    cursor = index + len(token)
                    return
                if proc.returncode is not None:
                    break
                await asyncio.sleep(.05)
            raise ValueError(f'guest did not reach {expected}, see {log}')

        try:
            await marker('ready')
            async with (sendspin if protocol == 'sendspin' else esphome)(channel) as (volume, mute, read, profile):
                states = [await wait_state(read, (33, False))]
                for level in (27, 0, 27, 53):
                    if level == 0:
                        mute(True)
                    elif read()[1]:
                        mute(False)
                    else:
                        volume(level)
                    await marker(f'stereo {level}')
                    states.append(await wait_state(read, (27 if not level and protocol == 'sendspin' else level, not level)))
                await marker('locked')
                volume(91)
                await marker('rejected')
                await asyncio.sleep(.25)
                states.append(read())
                check(states[-1] == (53, False), 'failed command changed peer state')
                volume(41)
                await marker('stereo 41')
                states.append(await wait_state(read, (41, False)))
                await marker('local 33')
                states.append(await wait_state(read, (33, False)))
                await marker(protocol + ' complete')
            check(await proc.wait() == 0, 'QEMU failed')
        finally:
            if proc.returncode is None:
                proc.kill()
                await proc.wait()
    raw = log.read_bytes()
    firmware = evidence(raw.decode().replace('\r\n', '\n'), protocol)
    print('PASS S1-PEER', json.dumps(result(protocol, firmware, raw, profile, states)))


if __name__ == '__main__':
    # Do not copy transient pairing IDs from library logs into release evidence.
    # Connection, role, feedback and shutdown checks still fail the test directly.
    logging.getLogger('aiosendspin').addHandler(logging.NullHandler())
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('out', type=Path)
    parser.add_argument('protocol', choices=PROTOCOLS)
    args = parser.parse_args()
    with tempfile.TemporaryDirectory(dir='/tmp') as tmp:
        asyncio.run(asyncio.wait_for(run(args.out, args.protocol, Path(tmp) / 'peer.sock'), 100))
