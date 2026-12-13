// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"encoding/binary"
	"errors"
	"math"
)

// Small text-dependent template for the fixed four-syllable factory wake.
// Four time-normalized spectral envelopes, pitch distribution and spectral
// variation. Enrollment and recognition always run the identical transform.
type voicedFrame struct {
	bands [32]float64
	pitch float64
}

func voiceFrame(samples []float64) (voicedFrame, bool) {
	var f voicedFrame
	var energy float64
	for _, x := range samples {
		energy += x * x
	}
	if energy < 90*90*float64(len(samples)) {
		return f, false
	}
	// Normalized autocorrelation. Prefer the shortest strong period over
	// its multiples. Aperiodic frames do not participate in identity.
	var corr [222]float64
	peak := 0.
	for lag := 39; lag < len(corr); lag++ {
		var xy, xx, yy float64
		for i, x := range samples[lag:] {
			y := samples[i]
			xy += x * y
			xx += x * x
			yy += y * y
		}
		corr[lag] = xy / math.Sqrt(xx*yy+1)
		peak = math.Max(peak, corr[lag])
	}
	if peak < .48 {
		return f, false
	}
	for i := 40; i <= 220; i++ {
		if corr[i] >= peak*.90 && corr[i] >= corr[i-1] && corr[i] > corr[i+1] {
			f.pitch = 16000 / float64(i)
			break
		}
	}
	if f.pitch == 0 {
		return f, false
	}
	// Hann window, pre-emphasis and a compact Goertzel filter bank.
	var w [640]float64
	for i := 1; i < len(samples); i++ {
		w[i] = (samples[i] - .97*samples[i-1]) * (.5 - .5*math.Cos(2*math.Pi*float64(i)/639))
	}
	for i := 0; i < 128; i++ {
		frequency := 100 + float64(i)*43
		coeff := 2 * math.Cos(2*math.Pi*frequency/16000)
		var a, b float64
		for _, x := range w {
			a, b = x+coeff*a-b, a
		}
		f.bands[i/4] += a*a + b*b - coeff*a*b
	}
	var avg float64
	for i, p := range f.bands {
		f.bands[i] = math.Log(1 + p)
		avg += f.bands[i] / 32
	}
	for i := range f.bands {
		f.bands[i] -= avg
	}
	return f, true
}

func extractVoice(pcm []byte) (voiceVector, error) {
	var v voiceVector
	var window [640]float64
	var frames []voicedFrame
	for len(pcm) >= 1280 {
		for i := range window {
			window[i] = float64(int16(binary.LittleEndian.Uint16(pcm[2*i:])))
		}
		if f, ok := voiceFrame(window[:]); ok {
			frames = append(frames, f)
		}
		pcm = pcm[640:]
	}
	if len(frames) < 12 {
		return v, errors.New("too few voiced frames")
	}
	var count [4]int
	var means, variance [32]float64
	for i, f := range frames {
		section := 4 * i / len(frames)
		count[section]++
		for j, x := range f.bands {
			v[32*section+j] += float32(x)
			means[j] += x / float64(len(frames))
			variance[j] += x * x / float64(len(frames))
		}
		bin := math.Log2(f.pitch/72) * 12
		for j := 0; j < 32; j++ {
			d := float64(j) - bin
			v[128+j] += float32(math.Exp(-d * d / 4.5))
		}
	}
	for i, n := range count {
		for j := 0; j < 32; j++ {
			v[32*i+j] = v[32*i+j]/float32(n) - float32(.55*means[j])
		}
	}
	for i, x := range variance {
		v[160+i] = float32(math.Sqrt(math.Max(0, x-means[i]*means[i])))
	}
	for _, part := range []struct {
		a, b   int
		weight float64
	}{{0, 128, 1}, {128, 160, .85}, {160, 192, .28}} {
		var sum float64
		for _, x := range v[part.a:part.b] {
			sum += float64(x * x)
		}
		scale := float32(part.weight / math.Sqrt(sum+1e-9))
		for i := part.a; i < part.b; i++ {
			v[i] *= scale
		}
	}
	if !v.normalize() {
		return voiceVector{}, errors.New("invalid template")
	}
	return v, nil
}
