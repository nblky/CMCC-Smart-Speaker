import unittest
from concurrent.futures import ThreadPoolExecutor
from unittest.mock import Mock

from wyoming.asr import Transcribe, Transcript
from wyoming.audio import AudioChunk, AudioStart, AudioStop
from wyoming.client import AsyncTcpClient
from wyoming.error import Error
from wyoming.info import Describe, Info
from wyoming.ping import Ping, Pong

from server import MAX_BYTES, serve


class TestServer(unittest.IsolatedAsyncioTestCase):
    async def asyncSetUp(self):
        pool = self.enterContext(ThreadPoolExecutor(max_workers=1))
        self.transcribe = Mock(return_value="现在几点了")
        host = "127.0.0.1"
        server = await serve(host, 0, {host}, pool, self.transcribe)
        await self.enterAsyncContext(server)
        self.conn = await self.enterAsyncContext(
            AsyncTcpClient(host, server.sockets[0].getsockname()[1], read_timeout=2)
        )

    async def exchange(self, *events):
        for item in events:
            await self.conn.write_event(item.event())
        return await self.conn.read_event()

    async def test_description(self):
        pong = await self.exchange(Ping("test"))
        self.assertEqual(Pong.from_event(pong).text, "test")
        info = Info.from_event(await self.exchange(Describe()))
        self.assertIn("zh-CN", info.asr[0].models[0].languages)
        self.assertTrue(info.asr[0].requires_external_vad)

    async def test_ha(self):
        response = await self.exchange(
            Transcribe(language="zh"), AudioStart(16000, 2, 1),
            AudioChunk(16000, 2, 1, b"ab"), AudioChunk(16000, 2, 1, b"cd"), AudioStop(),
        )
        self.assertEqual(Transcript.from_event(response).text, "现在几点了")
        self.transcribe.assert_called_once_with(b"abcd")

    async def test_bad_format(self):
        response = await self.exchange(Transcribe(), AudioStart(48000, 2, 2))
        self.assertTrue(Error.is_type(response.type))
        self.transcribe.assert_not_called()

    async def test_too_long(self):
        response = await self.exchange(
            Transcribe(), AudioStart(16000, 2, 1), AudioChunk(16000, 2, 1, bytes(MAX_BYTES + 2))
        )
        self.assertTrue(Error.is_type(response.type))
        self.transcribe.assert_not_called()
