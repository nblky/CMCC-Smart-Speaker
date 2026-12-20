"""Check the local Wyoming service and optionally save a WAV without playback."""

import argparse
import asyncio
import wave
from time import monotonic

from wyoming.audio import AudioChunk, AudioStart, AudioStop
from wyoming.client import AsyncTcpClient
from wyoming.info import Describe, Info
from wyoming.tts import Synthesize, SynthesizeVoice


async def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("host")
    parser.add_argument("text", nargs="?", default="你好，语音合成服务已就绪。")
    parser.add_argument("--port", type=int, default=10200)
    parser.add_argument("--wav")
    args = parser.parse_args()

    def client():
        return AsyncTcpClient(args.host, args.port, connect_timeout=5, read_timeout=30)

    async with client() as conn:
        await conn.write_event(Describe().event())
        program = Info.from_event(await conn.read_event()).tts[0]
        voice = program.voices[0]
        print(program.name, voice.name, voice.languages)

    async with client() as conn:
        start = monotonic()
        await conn.write_event(Synthesize(args.text, SynthesizeVoice(name=voice.name)).event())
        event = await conn.read_event()
        if not event or not AudioStart.is_type(event.type):
            raise RuntimeError(event)
        fmt = AudioStart.from_event(event)
        if (fmt.rate, fmt.width, fmt.channels) != (16000, 2, 1):
            raise ValueError("Expected 16 kHz mono S16LE")
        audio = bytearray()
        while True:
            event = await conn.read_event()
            if event and AudioStop.is_type(event.type):
                break
            if not event or not AudioChunk.is_type(event.type):
                raise RuntimeError(event)
            if not audio:
                first = monotonic() - start
            audio.extend(AudioChunk.from_event(event).audio)
        if not audio or len(audio) % 2 or not any(audio):
            raise ValueError("Empty or invalid PCM")
        print(f"first={first:.3f}s elapsed={monotonic()-start:.3f}s audio={len(audio)/32000:.3f}s")

    if args.wav:
        with wave.open(args.wav, "wb") as wav:
            wav.setparams((1, 2, 16000, 0, "NONE", "not compressed"))
            wav.writeframes(audio)


if __name__ == "__main__":
    asyncio.run(main())
