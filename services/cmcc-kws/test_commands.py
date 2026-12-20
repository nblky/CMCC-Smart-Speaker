#!/usr/bin/env python3
# SPDX-License-Identifier: GPL-2.0-only
"""Exercise B/C audio turns using synthetic 16 kHz S16_LE clips only."""
from pathlib import Path
import collections
from array import array
import socket
import struct
import subprocess

root = Path('/build/cmcc-s1/target')
folder = Path('/commands')
client, child = socket.socketpair(socket.AF_UNIX, socket.SOCK_SEQPACKET)
client.settimeout(10)
process = subprocess.Popen([root / 'lib/ld-linux-aarch64.so.1', '--library-path',
                            f'/kws/usr/lib:{root}/lib:{root}/usr/lib', '/kws/usr/bin/cmcc-kws'],
                           stdin=child)
child.close()
actions = dict(zip("暂停播放 继续播放 停止播放 播放音乐 播放歌曲 音量加大 声音大点 音量减小 声音小点 上一首 下一首 打开蓝牙 关闭蓝牙".split(),
                   'PRSMMUUDDANBC', strict=True))


def replay(number, pcm, reset=False, chime_end=None, reason=None):
    if number:
        client.sendall(struct.pack('<cI', b'B' if chime_end is None else b'H', number))
    if reset:
        client.sendall(b'R')
    pcm += bytes(-len(pcm) % 32768)
    replies = []
    for offset in range(0, len(pcm), 512):
        if offset // 512 == chime_end:
            client.sendall(struct.pack('<cI', b'E', number))
        assert client.send(pcm[offset:offset+512]) == 512
        if (offset + 512) % 32768 == 0:
            while True:
                msg = client.recv(64)
                if msg == b'P':
                    break
                if not number:
                    assert msg == b'W', msg
                    replies.append('W')
                    continue
                kind, seq, code = struct.unpack('<cIc', msg)
                assert (kind, seq) == (b'C', number), (kind, seq, number)
                if reason:
                    assert code == reason, (code, reason)
                replies.append('-' if code in b'\0qemlr' else code.decode())
    assert len(replies) == 1, (number, replies)
    return replies[0]


try:
    assert replay(1, bytes(128000), reason=b'q') == '-'
    assert replay(2, bytes(32000), reset=True, reason=b'r') == '-'
    assert replay(4, bytes(144000), chime_end=-1, reason=b'l') == '-'
    assert replay(3, bytes(8000) + (folder/'Tingting-170-声音大点.pcm').read_bytes()*2 + bytes(128000)) == '-'
    wake = bytes(16000) + (folder/'Tingting-170-和苗和苗.pcm').read_bytes() + bytes(48000)
    assert replay(0, wake) == 'W'
    # Simulated post-AEC leakage. Keep synthetic background on before AND
    # after each spoken phrase, including the full end-of-utterance window.
    from math import sin, pi
    seq = 8000
    for rms in (0, 64, 120):
        background = [round(rms * 0.816 * (sin(2*pi*220*i/16000) + sin(2*pi*330*i/16000) +
                                         sin(2*pi*523*i/16000))) for i in range(65536)]
        trials, ok = 0, 0
        for word in ('暂停播放','继续播放','音量加大','音量减小','别把音量加大','播放周杰伦的晴天'):
            for sample in sorted(folder.glob('*-' + word + '.pcm')):
                data = array('h', sample.read_bytes())
                gain = 9000 / max(map(abs, data))
                mix = array('h', background)
                for i, val in enumerate(data):
                    mix[8000+i] += round(val * gain)
                seq += 1
                result = replay(seq, mix.tobytes())
                if word in actions:
                    trials += 1
                    ok += int(result == actions[word])
                if result not in ('-', actions.get(word)):
                    raise AssertionError((sample.name, rms, result))
        assert trials == 16 and ok >= 14, (rms, ok, trials)
        print('background rms', rms, 'matched', ok, 'of', trials)
    # 80 ms playback startup + the S1 prompt. Mix into the detector input,
    # not just an ALSA null output. Include starts after the old 1.44 s limit.
    tone = array('h', (folder / 'chime.raw').read_bytes())
    assert 15000 <= len(tone) <= 15360
    trials = 0
    for word in ('暂停播放','继续播放','停止播放','打开蓝牙','关闭蓝牙','别打开蓝牙','别关闭蓝牙'):
        clip = array('h', (folder / f'Tingting-170-{word}.pcm').read_bytes())
        for level in (0, .025, .10):
            for gap in (0, 200, 400, 600, 800, 1000, 1200, 1500, 1800):
                mix = array('h', bytes(144000))
                for i, value in enumerate(tone):
                    mix[1280 + i] = round(level * value)
                for i, value in enumerate(clip):
                    mix[gap * 16 + i] += round(.6 * value)
                seq += 1
                result = replay(seq, mix.tobytes(), chime_end=65)
                assert result == actions.get(word, '-'), (word, level, gap, result)
                trials += 1
    print('chime timing, including negative controls', trials, 'passed')
    # Keep the same single-turn decoder for speech over the end of the
    # prompt. Exercise a short residual AND separate negated utterances.
    residual = array('h', (folder/'Tingting-170-和苗和苗.pcm').read_bytes())[-2048:]
    trials = 0
    for word in ('暂停播放', '继续播放', '停止播放', '别继续播放', '我没说继续播放',
                 '不要播放', '别打开蓝牙', '别关闭蓝牙', '别把音量加大'):
        rate = 220 if word == '别继续播放' else 170
        clip = array('h', (folder / f'Tingting-{rate}-{word}.pcm').read_bytes())
        for artifact in ('tail', 'click'):
            for gap in (1200, 1800) if word in actions else (680, 880, 1200, 1800):
                mix = array('h', bytes(144000))
                for i, value in enumerate(tone):
                    mix[1280+i] = round(.08 * value)
                if artifact == 'tail':
                    for i, value in enumerate(residual):
                        mix[i] += round(.07 * value)
                else:
                    mix[1200] += 4000
                for i, value in enumerate(clip):
                    mix[gap * 16+i] += round(.6 * value)
                seq += 1
                result = replay(seq, mix.tobytes(), chime_end=63)
                assert result == actions.get(word, '-'), (word, artifact, gap, result)
                trials += 1
    print('chime residuals and prefixes', trials, 'passed')

    def burst(mix, frame, length, amplitude):
        for i in range(length * 256):
            mix[256 * frame + i] += round(amplitude * sin(2*pi*300*i/16000))

    # Model the measured S1 prompt residual, a quiet post-command tick,
    # and speech that starts before the satellite's chime-complete event.
    trials = 0
    for word in ('暂停播放', '继续播放', '停止播放', '别继续播放', '我没说继续播放',
                 '别打开蓝牙', '别关闭蓝牙', '别把音量加大'):
        rate = 220 if word == '别继续播放' else 170
        clip = array('h', (folder / f'Tingting-{rate}-{word}.pcm').read_bytes())
        for gap in (56, 77, 100):
            for kind in ('burst', 'split', 'tick', 'suffix', 'prefix'):
                mix = array('h', bytes(144000))
                burst(mix, 19, 11, 120)
                if kind == 'split':
                    # Tone suppression left a 48 ms hole in the burst.
                    mix[24*256:27*256] = array('h', bytes(3*512))
                burst(mix, 37, 1, 53)
                if kind == 'prefix':
                    burst(mix, 42, 10, 700)
                if kind == 'suffix':
                    burst(mix, gap + 80, 10, 700)
                if kind == 'tick':
                    burst(mix, gap + 80, 5, 53)
                for i, value in enumerate(clip):
                    mix[gap * 256+i] += round(.06 * value)
                seq += 1
                result = replay(seq, mix.tobytes(), chime_end=65)
                expected = '-' if kind in ('suffix', 'prefix') else actions.get(word, '-')
                assert result == expected, (word, gap, kind, result, expected)
                trials += 1
    print('mid-chime and separated ticks', trials, 'passed')

    results = collections.defaultdict(collections.Counter)
    n = 3
    for path in sorted(folder.glob('*.pcm')):
        word = path.stem.split('-')[-1]
        for offset in (0, 96):
            n += 1
            result = replay(n, bytes(32*(500+offset)) + path.read_bytes() + bytes(115200))
            results[word][result] += 1
    assert replay(0, wake) == 'W'
    for text, counter in results.items():
        if text in actions or counter.get('-',0) != sum(counter.values()):
            print(text, actions.get(text, '-'), dict(counter))
    print('correct',sum(results[t][c] for t,c in actions.items()),
          'of',sum(sum(results[t].values()) for t in actions))
    for text in actions:
        assert results[text][actions[text]], text
    for phrase, action in zip('暂停 播放 声音加 声音减 音量加 音量减'.split(), 'PRUDUD', strict=True):
        assert results[phrase][action] and set(results[phrase]) <= {action, '-'}, phrase
    for text in results:
        if text.startswith(('别','不要','不用','我没说','不暂停','不播放')) or text in (
                '播放周杰伦的晴天','播放歌曲红豆','把音量加到百分之五十','暂停营业','声音小点了吗'):
            assert set(results[text]) == {'-'}, text
        if text not in ('音量加大','声音大点','音量加','声音加'):
            assert results[text]['U'] == 0, text
        if text not in ('打开蓝牙', '关闭蓝牙'):
            assert not (set(results[text]) & {'B', 'C'}), text
        else:
            assert set(results[text]) <= {actions[text], '-'}, text
finally:
    client.close()
    assert process.wait(timeout=10) == 0
