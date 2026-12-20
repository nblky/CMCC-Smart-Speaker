"""Run on the board. Send a local WAV to STT only, never to HA's intent engine."""

import argparse
import asyncio
import wave
from time import monotonic

from wyoming.asr import Transcribe, Transcript
from wyoming.audio import AudioChunk, AudioStart, AudioStop
from wyoming.client import AsyncTcpClient
from wyoming.info import Describe, Info


async def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("host")
    parser.add_argument("files", nargs="*")
    parser.add_argument("--port", type=int, default=10300)
    args = parser.parse_args()

    def client():
        return AsyncTcpClient(args.host, args.port, connect_timeout=5, read_timeout=25)

    async with client() as conn:
        await conn.write_event(Describe().event())
        info = Info.from_event(await conn.read_event())
        print(info.asr[0].name, info.asr[0].models[0].languages)

    for filename in args.files:
        with wave.open(filename) as wav:
            if wav.getparams()[:3] != (1, 2, 16000):
                raise ValueError("Expected 16 kHz mono S16LE")
            async with client() as conn:
                await conn.write_event(Transcribe(language="zh-CN").event())
                await conn.write_event(AudioStart(16000, 2, 1).event())
                while samples := wav.readframes(320):
                    await conn.write_event(AudioChunk(16000, 2, 1, samples).event())
                start = monotonic()
                await conn.write_event(AudioStop().event())
                event = await conn.read_event()
                if not event or not Transcript.is_type(event.type):
                    raise RuntimeError(event)
                print(filename, f"{monotonic()-start:.3f}s", Transcript.from_event(event).text)


if __name__ == "__main__":
    asyncio.run(main())
