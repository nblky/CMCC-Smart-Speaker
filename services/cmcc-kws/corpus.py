#!/usr/bin/env python3
# SPDX-License-Identifier: GPL-2.0-only
"""Build a local synthetic Mandarin KWS test set with macOS say and ffmpeg."""
import argparse
from pathlib import Path
import subprocess
import tempfile


def generate(folder, voices, rates, phrases):
    folder.mkdir(parents=True, exist_ok=False)
    with tempfile.TemporaryDirectory() as tmp:
        audio = Path(tmp) / 'speech.aiff'
        for speaker, voice in enumerate(voices):
            for index, phrase in enumerate(phrases):
                for rate in (rates if index == 0 else [180]):
                    name = f'{"pos" if index == 0 else "neg"}-{speaker}-{rate}-{index}.pcm'
                    subprocess.run(['say', '-v', voice, '-r', str(rate), '-o', audio, phrase], check=True)
                    subprocess.run(['ffmpeg', '-v', 'error', '-i', audio, '-ar', '16000', '-ac', '1',
                                    '-f', 's16le', folder / name], check=True)
                    audio.unlink()


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('out', type=Path)
    parser.add_argument('--extra-voices', action='store_true',
                        help='add independent voices and connected commands to an existing corpus')
    args = parser.parse_args()
    if args.extra_voices:
        generate(args.out / 'independent',
                 ['Grandma (中文（中国大陆）)', 'Reed (中文（中国大陆）)',
                  'Rocko (中文（中国大陆）)', 'Shelley (中文（中国大陆）)'], [150, 185, 205],
                 ['禾苗禾苗', '我和苗苗在听歌', '和苗', '小猫小猫', '河面河面', '好妙好妙', '禾苗还小',
                  '今天我们来聊聊', '现在开始播放音乐', '请帮我再调高一点音量', '这就是我们刚才说的那个问题',
                  '我们明天一早去公园散步', '最近有没有看过什么好电影', '这首歌你是在哪里听到的',
                  '打开空调以后记得关门', '电视的声音好像有点大'])
        commands = args.out / 'commands'
        commands.mkdir()
        for index, phrase in enumerate(['禾苗禾苗打开客厅的灯', '禾苗禾苗，打开客厅的灯',
                                        '禾苗禾苗播放音乐', '禾苗禾苗，播放音乐']):
            generate(commands / str(index), ['Tingting', 'Sandy (中文（中国大陆）)',
                                             'Meijia', 'Reed (中文（中国大陆）)'],
                     [160, 185, 210], [phrase])
        raise SystemExit(0)
    generate(args.out / 'clips', ['Tingting', 'Eddy (中文（中国大陆）)', 'Meijia', 'Flo (中文（中国大陆）)'],
             [155, 180, 210], ['和苗和苗', '和苗', '禾苗长高了', '我和苗苗在听歌', '播个音乐', '我们和你一起玩',
                               '妙妙妙妙', '喵喵喵喵', '合影留念', '今天晚上几点钟回家', '耳机和音箱',
                               '喝牛奶喝牛奶', '打开客厅的灯', '欢迎回家'])
    # The homophone tests a second spelling and different TTS pronunciations.
    generate(args.out / 'holdout', ['Tingting', 'Sandy (中文（中国大陆）)', 'Meijia', 'Grandpa (中文（中国大陆）)'],
             [145, 175, 195], ['禾苗禾苗', '禾苗长高了', '河马河马', '和苗同学', '喝酒喝酒', '你好和苗', '禾苗还没发芽',
                               '猫猫猫猫', '喵喵和苗', '你好你好', '我的耳机在哪里', '和妙妙一起玩', '米饭和面条',
                               '音量加一点', '帮我关掉电视', '今天是什么日子'])
