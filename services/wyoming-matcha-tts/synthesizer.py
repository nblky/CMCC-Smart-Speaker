"""Run the pinned RCDL RKNN Matcha and Vocos exports on one worker thread."""

from pathlib import Path

import numpy as np
from rknnlite.api import RKNNLite

from frontend import Frontend

RATE = 16000
HOP = 256
FFT = 1024
WINDOW = np.hanning(FFT + 1)[:-1].astype(np.float32)
# Reuse one reduced-noise starting point so cached and uncached replies agree.
NOISE = np.random.default_rng(5).standard_normal((1, 80, 512), dtype=np.float32) * 0.65


def istft(spectrum):
    """Centered inverse STFT with a periodic Hann and overlap normalization."""
    blocks = np.fft.irfft(spectrum, n=FFT, axis=1) * WINDOW
    size = HOP * (len(blocks) - 1) + FFT
    wave = np.zeros(size, dtype=np.float32)
    weight = np.zeros_like(wave)
    squared = WINDOW ** 2
    for i, block in enumerate(blocks):
        start = i * HOP
        wave[start:start + FFT] += block
        weight[start:start + FFT] += squared
    center = slice(FFT // 2, -FFT // 2)
    return wave[center] / weight[center]


def pcm16(wave):
    if not wave.size or not np.isfinite(wave).all():
        raise RuntimeError("Invalid waveform")
    # Shorten long model-generated pauses without clipping quiet consonants.
    active = np.flatnonzero(np.abs(wave) > 0.004)
    if not active.size:
        raise RuntimeError("Empty speech")
    # Cap the silence at either edge so adjacent phrases sound continuous.
    margin = RATE // 16
    wave = wave[max(0, active[0] - margin):active[-1] + 1 + margin]
    active = np.flatnonzero(np.abs(wave) > 0.004)
    edges = np.r_[-1, active, len(wave)]
    start = 0
    parts = []
    for i in np.flatnonzero(np.diff(edges) > int(RATE * 0.28)):
        end = edges[i] + 1
        gap = edges[i + 1] - end
        parts.append(wave[start:end + gap // 8])
        start = edges[i + 1] - gap // 8
    parts.append(wave[start:])
    wave = np.concatenate(parts)
    gain = min(2.5, 0.94 / np.max(np.abs(wave)))
    return np.rint(wave * (32767 * gain)).astype("<i2").tobytes()


def trim_phrase(pcm):
    """Leave 25 ms of quiet at each end of the two parts of a percentage."""
    samples = np.frombuffer(pcm, dtype="<i2")
    active = np.flatnonzero(np.abs(samples) > 165)
    if not active.size:
        return pcm
    margin = RATE // 40
    return samples[max(0, active[0] - margin):active[-1] + margin].tobytes()


def infer(model, *args):
    out = model.inference(inputs=list(args), data_format=["nchw"] * len(args))
    if not out or any(not np.isfinite(a).all() for a in out):
        raise RuntimeError("Invalid RKNN output")
    return out


class Synthesizer:
    def __init__(self, path=Path("models")):
        self.frontend = Frontend(path)
        self.table = np.load(path / "matcha_zh_en_embedding.npy", allow_pickle=False)
        self.models = []
        try:
            for filename in ("matcha_zh_en_enc_l128_fp16_rk3588.rknn",
                             "matcha_zh_en_dec_t512_fp16_rk3588.rknn",
                             "vocos_16k_t256_fp16_rk3588.rknn"):
                rk = RKNNLite()
                self.models.append(rk)
                if rk.load_rknn(str(path / filename)) or rk.init_runtime(core_mask=RKNNLite.NPU_CORE_AUTO):
                    raise RuntimeError(f"Cannot initialize {filename}")
            self.encoder, self.decoder, self.vocos = self.models
            # Use the same Matcha voice for the fixed phrase and its variable
            # context, without predicting both sets of syllables together.
            percent = next(self.frontend.encode("百分之。"))
            self.percent_prefix = percent[:-1]
            self.percent_pcm = trim_phrase(self._render(percent))
            self.closed = next(self.frontend.encode("已关闭。"))
            self.closed_pcm = self._render(self.closed)
        except Exception:
            self.close()
            raise

    def close(self):
        while self.models:
            self.models.pop().release()

    def vocode(self, mel):
        # Include 32 neighboring frames on either side of each 192-frame block.
        frames = mel.shape[-1]
        padded = np.pad(mel, ((0, 0), (0, 0), (32, 224)), constant_values=-16)
        spectra = []
        for start in range(0, frames, 192):
            chunk = np.ascontiguousarray(padded[:, :, start:start + 256])
            log_mag, phase = infer(self.vocos, chunk)
            keep = slice(32, 32 + min(192, frames - start))
            mag = np.exp(np.minimum(log_mag[0, :, keep], np.log(100.0)))
            spectra.append((mag * np.exp(1j * phase[0, :, keep])).T)
        return istft(np.concatenate(spectra))

    def synthesize(self, ids):
        if ids == self.closed:
            return self.closed_pcm
        k = len(self.percent_prefix)
        if len(ids) > k + 1 and ids[:k] == self.percent_prefix:
            return self.percent_pcm + trim_phrase(self._render(ids[k:]))
        return self._render(ids)

    def _render(self, ids):
        n = len(ids)
        if not 1 <= n <= 128:
            raise ValueError("Invalid input length")
        x = np.zeros((1, 192, 128), dtype=np.float32)
        x[0, :, :n] = self.table[ids].T
        mask = np.zeros((1, 1, 128), dtype=np.float32)
        mask[:, :, :n] = 1
        mu, logw = infer(self.encoder, x, mask)
        counts = np.ceil(np.exp(np.clip(logw[0, 0, :n], -10, 10))).astype(int)
        frames = int(counts.sum())
        if frames > 512:
            if n < 2:
                raise RuntimeError("Excessive token duration")
            mid = n // 2
            return self._render(ids[:mid]) + self._render(ids[mid:])
        y = np.zeros((1, 80, 512), dtype=np.float32)
        y[:, :, :frames] = np.repeat(mu[:, :, :n], counts, axis=2)
        mask = np.zeros((1, 1, 512), dtype=np.float32)
        mask[:, :, :frames] = 1
        mel, = infer(self.decoder, y, mask, NOISE * mask)
        return pcm16(self.vocode(mel[:, :, :frames]))
