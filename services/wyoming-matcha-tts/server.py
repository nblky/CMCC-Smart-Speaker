"""Single-worker Wyoming text-to-speech server for a trusted Home Assistant."""

import argparse
import asyncio
import logging
from concurrent.futures import ThreadPoolExecutor
from time import monotonic

from wyoming.audio import AudioChunk, AudioStart, AudioStop
from wyoming.error import Error
from wyoming.event import async_read_event, async_write_event
from wyoming.info import Attribution, Describe, Info, TtsProgram, TtsVoice
from wyoming.ping import Ping, Pong
from wyoming.tts import Synthesize

RATE = 16000
MAX_TEXT = 1000
SOURCE = Attribution("RCDL Matcha", "https://huggingface.co/ruisv/rcdl-matcha-tts")
# HA includes the requested voice in its TTS cache key. Keep legacy requests
# working while the integration reloads and the assistant switches voices.
VOICE = TtsVoice("matcha-zh-v2", SOURCE, True, "Matcha 普通话 v2", "2", ["zh-CN", "zh"])
INFO = Info(tts=[TtsProgram(
    "Matcha-TTS RK3588S", SOURCE, True, "Matcha + Vocos RKNN", "2", [VOICE],
)])


async def serve(host, port, clients, pool, model):
    slots = asyncio.Semaphore(4)

    async def send_audio(writer, request):
        text = request.text
        voice = request.voice
        if not isinstance(text, str) or not 0 < len(text) <= MAX_TEXT:
            raise ValueError("Invalid length")
        if voice and (voice.name not in (None, "matcha-zh", VOICE.name) or
                      voice.language and voice.language not in VOICE.languages):
            raise ValueError("Unsupported voice")
        if slots.locked():
            await async_write_event(Error("Server busy", "busy").event(), writer)
            return
        async with slots:
            sentences = list(model.frontend.encode(text))
            if not sentences:
                raise ValueError("No spoken text")
            start = monotonic()
            total = 0
            for ids in sentences:
                pcm = await asyncio.get_running_loop().run_in_executor(pool, model.synthesize, ids)
                if not total:
                    first = monotonic() - start
                    await async_write_event(AudioStart(RATE, 2, 1).event(), writer)
                total += len(pcm)
                for i in range(0, len(pcm), 4096):
                    event = AudioChunk(RATE, 2, 1, pcm[i:i + 4096]).event()
                    await async_write_event(event, writer)
            await async_write_event(AudioStop().event(), writer)
            logging.info("peer=%s characters=%d audio=%.2fs first=%.3fs elapsed=%.3fs",
                         writer.get_extra_info("peername")[0], len(text),
                         total / (RATE * 2), first, monotonic() - start)

    async def handle(reader, writer):
        try:
            if writer.get_extra_info("peername")[0] not in clients:
                return
            async with asyncio.timeout(60):
                while (event := await async_read_event(reader)) is not None:
                    if Describe.is_type(event.type):
                        await async_write_event(INFO.event(), writer)
                        return
                    if Ping.is_type(event.type):
                        await async_write_event(Pong(Ping.from_event(event).text).event(), writer)
                    elif Synthesize.is_type(event.type):
                        await send_audio(writer, Synthesize.from_event(event))
                        return
                    else:
                        raise ValueError("Unsupported event")
        except (ConnectionError, TimeoutError):
            pass
        except (KeyError, ValueError, TypeError):
            await async_write_event(Error("Invalid TTS request", "invalid-request").event(), writer)
        except Exception:
            logging.exception("Synthesis failed")
            await async_write_event(Error("Synthesis failed", "tts-failed").event(), writer)
        finally:
            writer.close()

    return await asyncio.start_server(handle, host, port)


async def main():
    from synthesizer import Synthesizer

    parser = argparse.ArgumentParser()
    parser.add_argument("--host", required=True)
    parser.add_argument("--port", type=int, default=10200)
    parser.add_argument("--ha", required=True)
    args = parser.parse_args()
    logging.basicConfig(level=logging.INFO, format="%(levelname)s %(message)s")
    with ThreadPoolExecutor(max_workers=1) as pool:
        loop = asyncio.get_running_loop()
        model = await loop.run_in_executor(pool, Synthesizer)
        try:
            await loop.run_in_executor(pool, model.synthesize, next(model.frontend.encode("你好。")))
            server = await serve(args.host, args.port, {args.host, args.ha}, pool, model)
            logging.info("Wyoming TTS ready on %s:%d", args.host, args.port)
            async with server:
                await server.serve_forever()
        finally:
            await loop.run_in_executor(pool, model.close)


if __name__ == "__main__":
    try:
        asyncio.run(main())
    except KeyboardInterrupt:
        pass
