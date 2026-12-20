import unittest
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path
from unittest.mock import Mock

from wyoming.audio import AudioChunk, AudioStart, AudioStop
from wyoming.client import AsyncTcpClient
from wyoming.error import Error
from wyoming.info import Describe, Info
from wyoming.ping import Ping, Pong
from wyoming.tts import Synthesize, SynthesizeVoice

from frontend import Frontend, normalize
from server import MAX_TEXT, serve


class TestChinese(unittest.TestCase):
    def test_numbers(self):
        for raw, spoken in [
            ("8:05", "八点零五分"), ("12:00", "十二点整"),
            ("00:01:30", "零点零一分三十秒"), ("-3.5°C", "零下三点五度"),
            ("湿度 61.5％", "湿度百分之六十一点五"), ("2026年", "二零二六年"),
            ("103秒", "一百零三秒"), ("10分钟", "十分钟"), ("10011", "一万零一十一"),
        ]:
            with self.subTest(raw=raw):
                self.assertEqual(normalize(raw), spoken)

    @unittest.skipUnless(Path("models/matcha_zh_en_tokens.txt").is_file(), "needs models")
    def test_sentences(self):
        f = Frontend(Path("models"))
        parts = ["现在是上午8:30，", "客厅温度是23.5度，", "湿度是60%。"]
        self.assertEqual(list(f.encode("".join(parts))), [ids for p in parts for ids in f.encode(p)])
        ids = list(f.encode("灯" * 100))
        self.assertEqual(sum(chunk.count(f.lexicon["灯"][0]) for chunk in ids), 100)
        self.assertEqual(list(f.encode("  ？！ ")), [])

    @unittest.skipUnless(Path("models/matcha_zh_en_tokens.txt").is_file(), "needs models")
    def test_status_and_percentages(self):
        f = Frontend(Path("models"))

        def encode(text):
            return list(f.encode(text))

        self.assertEqual(encode("客餐厅风扇灯已关闭"),
                         encode("客餐厅风扇灯。") + encode("已关闭。"))
        self.assertEqual(encode("已关闭"), [[1948, 656, 184, 5]])
        self.assertEqual(encode("湿度是 60％。"), encode("湿度是百分之六十。"))
        self.assertEqual(encode("湿度是 60％。"), encode("湿度是。") + encode("60%"))
        self.assertEqual(encode("相对湿度是65.5%，风扇已关闭。"),
                         encode("相对湿度是。") + encode("65.5%") + encode("风扇已关闭。"))
        for value in range(101):
            percent = encode(f"{value}%")
            self.assertEqual(percent[0][:3], [148, 556, 2081])
            self.assertEqual(encode(f"电量为{value}%"), encode("电量为。") + percent)


class TestServer(unittest.IsolatedAsyncioTestCase):
    async def asyncSetUp(self):
        pool = self.enterContext(ThreadPoolExecutor(max_workers=1))
        host = "127.0.0.1"
        self.model = Mock()
        self.model.frontend.encode.return_value = [[1], [2]]
        self.model.synthesize.side_effect = [b"ab" * 3000, b"cd"]
        server = await serve(host, 0, {host}, pool, self.model)
        await self.enterAsyncContext(server)
        self.conn = await self.enterAsyncContext(
            AsyncTcpClient(host, server.sockets[0].getsockname()[1], read_timeout=2)
        )

    async def exchange(self, request):
        await self.conn.write_event(request.event())
        return await self.conn.read_event()

    async def test_description(self):
        self.assertEqual(Pong.from_event(await self.exchange(Ping("test"))).text, "test")
        program = Info.from_event(await self.exchange(Describe())).tts[0]
        self.assertEqual(program.voices[0].name, "matcha-zh-v2")
        self.assertIn("zh-CN", program.voices[0].languages)
        self.assertFalse(program.supports_synthesize_streaming)

    async def test_audio(self):
        voice = SynthesizeVoice(name="matcha-zh-v2", language="zh-CN")
        start = AudioStart.from_event(await self.exchange(Synthesize("你好。", voice)))
        self.assertEqual((start.rate, start.width, start.channels), (16000, 2, 1))
        chunks = []
        while True:
            event = await self.conn.read_event()
            if AudioStop.is_type(event.type):
                break
            chunks.append(AudioChunk.from_event(event).audio)
        self.assertEqual(b"".join(chunks), b"ab" * 3000 + b"cd")
        self.assertEqual(len(chunks), 3)

    async def test_legacy_voice(self):
        self.model.frontend.encode.return_value = [[1]]
        event = await self.exchange(Synthesize("你好", SynthesizeVoice(name="matcha-zh")))
        self.assertTrue(AudioStart.is_type(event.type))
        while not AudioStop.is_type((await self.conn.read_event()).type):
            pass

    async def test_unsupported_voice(self):
        event = await self.exchange(Synthesize("你好", SynthesizeVoice(name="other")))
        self.assertTrue(Error.is_type(event.type))
        self.model.synthesize.assert_not_called()

    async def test_empty(self):
        self.model.frontend.encode.return_value = []
        self.assertTrue(Error.is_type((await self.exchange(Synthesize("。"))).type))
        self.model.synthesize.assert_not_called()

    async def test_too_long(self):
        event = await self.exchange(Synthesize("你" * (MAX_TEXT + 1)))
        self.assertTrue(Error.is_type(event.type))
        self.model.synthesize.assert_not_called()
