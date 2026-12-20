// SPDX-License-Identifier: GPL-2.0-only
package acoustics

import (
	"errors"
	"math"
	"math/cmplx"
	"slices"
)

// Adapted from PR #1 (f0d0535). S1 uses three 3 s captures, not the
// startup chime. No band below the sweep range is used to adjust EQ.
type MicHealth struct {
	Channel      int     `json:"channel"`
	DelayMs      float64 `json:"delayMs"`
	GainRelDB    float64 `json:"gainRelDb"`
	NoiseFloorDB float64 `json:"noiseFloorDb"`
	Coherence    float64 `json:"coherence"`
	Clipped      int     `json:"clipped"`
	Status       string  `json:"status"` // "ok", "degraded", "fault"
}

type ArrayHealth struct {
	Mics      [4]MicHealth `json:"mics"`
	Coherence float64      `json:"coherence"`
	QualityOK bool         `json:"qualityOk"`
}

func MeasureRoomArray(capture []int16) (RoomProfile, error) {
	const stride, mics, fftSize = 10, 4, 65536
	if len(capture) != 3*Rate*stride {
		return RoomProfile{}, errors.New("incomplete four-mic sweep")
	}
	failed := errors.New("no repeatable acoustic response from microphone array and playback reference")

	frames := len(capture) / stride
	ref := make([]float64, frames)
	var refMean float64
	refIdx := stride - 2
	for i := 0; i < frames; i++ {
		row := i * stride
		if capture[row+refIdx] >= 32760 || capture[row+refIdx] <= -32760 || capture[row+refIdx+1] >= 32760 || capture[row+refIdx+1] <= -32760 {
			return RoomProfile{}, failed
		}
		v := (float64(capture[row+refIdx]) + float64(capture[row+refIdx+1])) / (2 * 32768.0)
		ref[i] = v
		refMean += v
	}
	refMean /= float64(frames)
	var refEnergy float64
	refPeak := 0.0
	activeStart, activeEnd := -1, -1
	for i := range ref {
		v := ref[i] - refMean
		ref[i] = v
		refEnergy += v * v
		if a := math.Abs(v); a > refPeak {
			refPeak = a
		}
		if math.Abs(v) > 0.0025 {
			if activeStart < 0 {
				activeStart = i
			}
			activeEnd = i
		}
	}
	if refEnergy < 1e-4 || refPeak < 0.005 || activeEnd-activeStart < Rate/2 {
		return RoomProfile{}, failed
	}

	refFFT := make([]complex128, fftSize)
	for i, v := range ref {
		refFFT[i] = complex(v, 0)
	}
	transform(refFFT, false)

	var peakPower float64
	for _, v := range refFFT {
		peakPower = max(peakPower, norm(v))
	}
	// Precompute Hann window for Welch energy-weighted coherence (4096-pt = 256 ms).
	const cohN = 4096
	const cohHop = cohN / 2
	hann := make([]float64, cohN)
	for i := range hann {
		hann[i] = 0.5 * (1 - math.Cos(2*math.Pi*float64(i)/float64(cohN-1)))
	}
	sxx := make([]float64, cohN/2+1)
	var refFrames [][]complex128
	cohLo := activeStart
	cohHi := min(frames, activeEnd+Rate/8)
	if cohHi-cohLo < cohN {
		cohLo = max(0, frames/2-cohN/2)
		cohHi = min(frames, cohLo+cohN)
	}
	for off := cohLo; off+cohN <= cohHi; off += cohHop {
		buf := make([]complex128, cohN)
		for i := 0; i < cohN; i++ {
			buf[i] = complex(ref[off+i]*hann[i], 0)
		}
		transform(buf, false)
		for k := 0; k <= cohN/2; k++ {
			sxx[k] += norm(buf[k])
		}
		refFrames = append(refFrames, buf[:cohN/2+1])
	}

	type chMeas struct {
		delayIdx int
		delayMs  float64
		drrDB    float64
		directDB float64
		noiseDB  float64
		coh      float64
		clipped  int
		ir       []float64
	}
	meas := make([]chMeas, mics)

	// Reuse the transform and coherence buffers for each physical mic.
	mic := make([]float64, frames)
	micFFT := make([]complex128, fftSize)
	syy := make([]float64, cohN/2+1)
	sxy := make([]complex128, cohN/2+1)
	buf := make([]complex128, cohN)
	for ch := 0; ch < mics; ch++ {
		clear(micFFT)
		clear(syy)
		clear(sxy)
		var mean float64
		clipped := 0
		for i := 0; i < frames; i++ {
			raw := capture[i*stride+ch]
			if raw >= 32760 || raw <= -32760 {
				clipped++
			}
			v := float64(raw) / 32768.0
			mic[i] = v
			mean += v
		}
		mean /= float64(frames)
		for i := range mic {
			mic[i] -= mean
		}

		// Estimate true quiet noise floor from the quietest 200 ms window (immune to ADC cold-start transient).
		const winQuiet = Rate / 5
		minVar := math.Inf(1)
		for off := 0; off+winQuiet <= frames; off += winQuiet / 2 {
			var wMean, wSq float64
			for i := 0; i < winQuiet; i++ {
				wMean += mic[off+i]
			}
			wMean /= float64(winQuiet)
			for i := 0; i < winQuiet; i++ {
				d := mic[off+i] - wMean
				wSq += d * d
			}
			v := wSq / float64(winQuiet)
			if v < minVar {
				minVar = v
			}
		}
		if math.IsInf(minVar, 1) || minVar < 1e-12 {
			minVar = 1e-12
		}
		noiseDB := 10 * math.Log10(minVar)

		for i, v := range mic {
			micFFT[i] = complex(v, 0)
		}
		transform(micFFT, false)

		// Noise-floor MMSE Wiener deconvolution.
		reg := max(2.0*minVar*float64(frames), 1e-8*peakPower)
		hFFT := micFFT
		for k := 0; k < fftSize; k++ {
			p := norm(refFFT[k])
			hFFT[k] = micFFT[k] * cmplx.Conj(refFFT[k]) / complex(p+reg, 0)
		}
		transform(hFFT, true)

		searchLen := min(Rate/8, fftSize/2)
		peak := 0
		peakMag := 0.0
		for i := 0; i < searchLen; i++ {
			m := math.Abs(real(hFFT[i]))
			if m > peakMag {
				peakMag = m
				peak = i
			}
		}
		var direct, tail float64
		d0 := max(0, peak-Rate/1000)
		d1 := min(fftSize, peak+Rate/125)
		t1 := min(fftSize, peak+Rate/4)
		for i := d0; i < d1; i++ {
			v := real(hFFT[i])
			direct += v * v
		}
		for i := d1; i < t1; i++ {
			v := real(hFFT[i])
			tail += v * v
		}
		drr := 10 * math.Log10(direct/max(tail, direct/10000+1e-18)+1e-18)
		directDB := 10 * math.Log10(direct+1e-18)

		// A maximum pre-delay of 127 plus 128 taps bounds the required prefix.
		irCopy := make([]float64, echoPreDelayMax+echoTaps)
		for i := range irCopy {
			irCopy[i] = real(hFFT[i])
		}
		// Energy-weighted Welch coherence over 55 - 2000 Hz.
		for fIdx, xw := range refFrames {
			off := cohLo + fIdx*cohHop
			for i := 0; i < cohN; i++ {
				buf[i] = complex(mic[off+i]*hann[i], 0)
			}
			transform(buf, false)
			for k := 0; k <= cohN/2; k++ {
				syy[k] += norm(buf[k])
				sxy[k] += buf[k] * cmplx.Conj(xw[k])
			}
		}
		var cohNum, cohDen float64
		cohStep := float64(Rate) / float64(cohN)
		kStart := max(1, int(math.Ceil(55.0/cohStep)))
		kStop := min(cohN/2, int(math.Floor(2000.0/cohStep)))
		for k := kStart; k <= kStop; k++ {
			if sxx[k] > 0 && syy[k] > 0 {
				g2 := norm(sxy[k]) / (sxx[k] * syy[k])
				if g2 > 1 {
					g2 = 1
				}
				cohNum += g2 * sxx[k]
				cohDen += sxx[k]
			}
		}
		wCoh := 0.0
		if cohDen > 0 {
			wCoh = cohNum / cohDen
		}

		meas[ch] = chMeas{
			delayIdx: peak,
			delayMs:  float64(peak) * 1000.0 / float64(Rate),
			drrDB:    drr,
			directDB: directDB,
			noiseDB:  noiseDB,
			coh:      wCoh,
			clipped:  clipped,

			ir: irCopy,
		}
	}

	// Compute median delay and median direct gain across all mics for consistency check.
	gains := make([]float64, mics)
	delays := make([]float64, mics)
	for i, m := range meas {
		gains[i] = m.directDB
		delays[i] = m.delayMs
	}
	medGain := medianFloat64(gains)
	medDelay := medianFloat64(delays)

	var health [4]MicHealth
	var healthyIdx []int
	var cohSum, drrSum float64
	for i, m := range meas {
		relGain := m.directDB - medGain
		delayDiff := math.Abs(m.delayMs - medDelay)
		status := "ok"
		switch {
		case m.clipped > 20 || m.directDB < -75 || relGain < -10.0 || m.coh < 0.35:
			status = "fault"
		case relGain < -3.5 || relGain > 4.5 || delayDiff > 0.5 || m.noiseDB > -42.0:
			status = "degraded"
		}
		health[i] = MicHealth{
			Channel:      i,
			DelayMs:      round3(m.delayMs),
			GainRelDB:    round2(relGain),
			NoiseFloorDB: round1(m.noiseDB),
			Coherence:    round3(m.coh),
			Clipped:      m.clipped,
			Status:       status,
		}
		if status != "fault" {
			healthyIdx = append(healthyIdx, i)
			cohSum += m.coh
			drrSum += m.drrDB
		}
	}

	if len(healthyIdx) < 3 {
		return RoomProfile{}, errors.New("fewer than three working microphones")
	}
	validDelays := make([]float64, 0, 4)
	for _, idx := range healthyIdx {
		validDelays = append(validDelays, meas[idx].delayMs)
	}
	medDelay = medianFloat64(validDelays)
	avgCoh := cohSum / float64(len(healthyIdx))
	if avgCoh < .70 {
		return RoomProfile{}, errors.New("weak sweep coherence")
	}
	var earlyIRs [4][]float32
	preDelay := echoOffset(medDelay)
	for _, ch := range healthyIdx {
		m := meas[ch]
		if health[ch].Status != "ok" || m.delayIdx < preDelay || m.delayIdx >= preDelay+echoTaps {
			continue
		}
		ir := make([]float32, echoTaps)
		for t := range ir {
			ir[t] = float32(m.ir[preDelay+t])
		}
		earlyIRs[ch] = ir
	}
	return RoomProfile{
		DelayMs: round3(medDelay), DirectToReverbDB: round2(drrSum / float64(len(healthyIdx))),
		Array: &ArrayHealth{Mics: health, Coherence: round3(avgCoh), QualityOK: true}, EarlyIR: &earlyIRs,
	}, nil
}

func medianFloat64(vals []float64) float64 {
	if len(vals) == 0 {
		return 0
	}
	cp := slices.Clone(vals)
	slices.Sort(cp)
	mid := len(cp) / 2
	if len(cp)%2 == 1 {
		return cp[mid]
	}
	return 0.5 * (cp[mid-1] + cp[mid])
}

func round1(v float64) float64 { return math.Round(v*10) / 10 }
func round2(v float64) float64 { return math.Round(v*100) / 100 }
func round3(v float64) float64 { return math.Round(v*1000) / 1000 }
