"""Wyoming STT for one RK3588 NPU and a trusted Home Assistant host."""

import argparse
import asyncio
import logging
from concurrent.futures import ThreadPoolExecutor
from time import monotonic

from wyoming.asr import Transcribe, Transcript
from wyoming.audio import AudioChunk, AudioStart, AudioStop
from wyoming.error import Error
from wyoming.event import async_read_event, async_write_event
from wyoming.info import AsrModel, AsrProgram, Attribution, Describe, Info
from wyoming.ping import Ping, Pong

FORMAT = {"rate": 16000, "width": 2, "channels": 1}
MAX_BYTES = 15 * 32000
LANGUAGES = ["zh-CN", "zh"]
SOURCE = Attribution("Qwen3-ASR", "https://huggingface.co/Qwen/Qwen3-ASR-0.6B")
MODEL = AsrModel("Qwen3-ASR-0.6B", SOURCE, True, "Mandarin", "1", LANGUAGES)
INFO = Info(asr=[AsrProgram(
    "Qwen3-ASR RK3588S", SOURCE, True, "Chinese (Rockchip NPU)", "1",
    models=[MODEL], requires_external_vad=True,
)])


async def receive(reader, writer):
    """Accept one HA utterance. Audio is raw signed PCM, without a WAV header."""
    language = None
    pcm = None
    while (event := await async_read_event(reader)) is not None:
        if Describe.is_type(event.type):
            await async_write_event(INFO.event(), writer)
            return None
        if Ping.is_type(event.type):
            await async_write_event(Pong(Ping.from_event(event).text).event(), writer)
        elif Transcribe.is_type(event.type):
            language = Transcribe.from_event(event).language or "zh-CN"
            if language not in LANGUAGES:
                raise ValueError("Unsupported language")
        elif AudioStart.is_type(event.type) or AudioChunk.is_type(event.type):
            if any(event.data.get(k) != v for k, v in FORMAT.items()):
                raise ValueError("Expected 16 kHz mono S16LE")
            if AudioStart.is_type(event.type):
                if language is None or pcm is not None:
                    raise ValueError("Unexpected audio-start")
                pcm = bytearray()
            else:
                if pcm is None:
                    raise ValueError("Missing audio-start")
                if event.payload:
                    pcm.extend(event.payload)
                if len(pcm) > MAX_BYTES:
                    raise ValueError("Speech exceeds 15 seconds")
        elif AudioStop.is_type(event.type):
            if pcm is None or len(pcm) % 2:
                raise ValueError("Invalid audio")
            return language, pcm
    return None


async def serve(host, port, clients, pool, transcribe):
    async def handle(reader, writer):
        try:
            if writer.get_extra_info("peername")[0] not in clients:
                return
            try:
                async with asyncio.timeout(40):
                    request = await receive(reader, writer)
            except (ValueError, KeyError, TypeError):
                await async_write_event(Error("Invalid speech request", "invalid-audio").event(), writer)
                return
            if request is None:
                return
            language, pcm = request
            start = monotonic()
            try:
                text = await asyncio.get_running_loop().run_in_executor(pool, transcribe, pcm)
            except Exception:
                logging.exception("NPU inference failed")
                await async_write_event(Error("Recognition failed", "asr-failed").event(), writer)
                return
            logging.info("audio=%.2fs elapsed=%.3fs characters=%d",
                         len(pcm) / 32000, monotonic() - start, len(text))
            await async_write_event(Transcript(text, language=language).event(), writer)
        except (ConnectionError, TimeoutError):
            pass
        finally:
            writer.close()

    return await asyncio.start_server(handle, host, port)


async def main():
    from recognizer import Recognizer

    parser = argparse.ArgumentParser()
    parser.add_argument("--host", required=True)
    parser.add_argument("--port", type=int, default=10300)
    parser.add_argument("--ha", required=True)
    args = parser.parse_args()
    logging.basicConfig(level=logging.INFO, format="%(levelname)s %(message)s")
    # Create and use the model on a single thread, leaving describe responsive.
    with ThreadPoolExecutor(max_workers=1) as pool:
        loop = asyncio.get_running_loop()
        model = await loop.run_in_executor(pool, Recognizer)
        try:
            server = await serve(args.host, args.port, {args.host, args.ha}, pool, model)
            logging.info("Wyoming STT ready on %s:%d", args.host, args.port)
            async with server:
                await server.serve_forever()
        finally:
            await loop.run_in_executor(pool, model.close)


if __name__ == "__main__":
    try:
        asyncio.run(main())
    except KeyboardInterrupt:
        pass
