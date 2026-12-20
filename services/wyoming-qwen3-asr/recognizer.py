"""Chinese Qwen3-ASR inference for the pinned 4 s and 15 s RK3588 models."""

from pathlib import Path

import numpy as np
from qwen3asr import Qwen3ASREngine

ROOT = Path(__file__).resolve().parent
RATE = 16000
WINDOW = np.hanning(401)[:-1]


def features(samples, filters, seconds):
    # The static encoder needs zero padding *after* log-mel normalization.
    n = len(samples) // 160
    frames = np.lib.stride_tricks.sliding_window_view(
        np.pad(samples, (200, 200), mode="reflect"), 400
    )[::160][:n]
    spectrum = np.fft.rfft(frames * WINDOW)
    log_mel = np.log10(np.maximum(1e-10, np.abs(spectrum) ** 2 @ filters))
    mel = np.zeros((1, 128, seconds * 100), np.float32)
    mel[0, :, :n] = ((np.maximum(log_mel, log_mel.max() - 8) + 4) / 4).T

    # 13 tokens per full second. The encoder attends in windows of 104.
    tokens = 13 * (n // 100) + (n % 100 + 7) // 8
    positions = np.arange(13 * seconds)
    window = positions // 104
    masked = (positions >= tokens) | (window[:, None] != window[None, :])
    mask = np.where(masked, -10000, 0).astype(np.float32)[None, :, :, None]
    return mel, mask, tokens


class Recognizer:
    def __init__(self):
        self.engine = Qwen3ASREngine(
            str(ROOT / "active"), platform="rk3588", decoder_quant="w8a8",
            lib_path=str(ROOT / "qwen/lib/librkllmrt.so"),
            enabled_cpus=4, max_context_len=1024, max_new_tokens=96,
            compact_suffix=False, verbose=False,
        )
        self.filters = np.load(ROOT / "active/mel_filters.npy")

    def __call__(self, pcm):
        samples = np.frombuffer(pcm, dtype="<i2").astype(np.float32) / 32768
        if len(samples) < RATE // 5 or np.max(np.abs(samples)) < 0.001:
            return ""
        if len(samples) < RATE:
            samples = np.pad(samples, (0, RATE - len(samples)))
        seconds = 4 if len(samples) <= 4 * RATE else 15
        mel, mask, tokens = features(samples, self.filters, seconds)
        # The upstream streaming wrapper applies a different mask and prints
        # transcripts. Call the pinned encoder and decoder directly instead.
        model = self.engine.encoder._models[seconds][0]
        hidden = model.inference(inputs=[mel, mask])[0]
        audio = hidden[0, :tokens]
        embedding, size = self.engine.build_embed(audio, language="Chinese")
        result = self.engine.decoder.run_embed(embedding, size)
        if result["ret_code"] or result["aborted"] or result["n_tokens_generated"] >= 96:
            raise RuntimeError("Incomplete decoder output")
        return result["text"].strip().rstrip("。！？?!.")

    def close(self):
        self.engine.close()
