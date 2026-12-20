// SPDX-License-Identifier: GPL-2.0-only
package acoustics

import (
	"errors"
	"math"
	"math/bits"
	"math/cmplx"
	"slices"
)

const SweepFrames = Rate + Rate/2

// DefaultS1BaselineDB is the real measured CMCC-S1 near-field baseline (1/3-octave
// band levels relative to 500 Hz) captured on 10.1.20.20 with chime 1.wav.
var DefaultS1BaselineDB = map[string]float64{
	"62":   -5.06,
	"125":  -0.86,
	"250":  3.90,
	"500":  0.00,
	"1000": -3.16,
}

type MicHealth struct {
	Channel      int     `json:"channel"`
	DelayMs      float64 `json:"delayMs"`
	GainRelDB    float64 `json:"gainRelDb"`
	NoiseFloorDB float64 `json:"noiseFloorDb"`
	Coherence    float64 `json:"coherence"`
	Clipped      int     `json:"clipped"`
	Status       string  `json:"status"` // "ok", "degraded", "fault"
}

type RoomProfile struct {
	DelayMs          float64            `json:"delayMs"`
	DirectToReverbDB float64            `json:"directToReverbDb"`
	Coherence        float64            `json:"coherence,omitempty"`
	BandsDB          map[string]float64 `json:"bandsDb,omitempty"`
	RoomEQHalfDB     [10]int            `json:"roomEqHalfDb,omitempty"`
	Mics             []MicHealth        `json:"mics,omitempty"`
	Source           string             `json:"source,omitempty"` // "boot", "manual", "sweep"
	UpdatedAt        int64              `json:"updatedAt,omitempty"`
	QualityOK        bool               `json:"qualityOk,omitempty"`
}

func Sweep() []int16 {
	const low, high = 200.0, 6900.0
	ratio := math.Log(high / low)
	data := make([]int16, SweepFrames+Rate/2)
	for i := 0; i < SweepFrames; i++ {
		phase := 2 * math.Pi * low * SweepFrames / Rate / ratio * math.Expm1(ratio*float64(i)/SweepFrames)
		window := min(1., float64(min(i, SweepFrames-1-i))/160.)
		data[i] = int16(2500 * window * math.Sin(phase))
	}
	return data
}

// MeasureRoom estimates the room impulse response using the recorded
// playback reference and a microphone from the same capture stream.
func MeasureRoom(mic, reference []int16) (RoomProfile, error) {
	failed := errors.New("no repeatable sweep response from microphone and playback reference")
	const fftSize = 65536
	if len(mic) != len(reference) || len(mic) < SweepFrames || len(mic) > fftSize {
		return RoomProfile{}, failed
	}
	var referenceEnergy float64
	input, output := make([]complex128, fftSize), make([]complex128, fftSize)
	for i, value := range reference {
		input[i] = complex(float64(value), 0)
		output[i] = complex(float64(mic[i]), 0)
		referenceEnergy += float64(value) * float64(value)
	}
	if referenceEnergy < 8e5 {
		return RoomProfile{}, failed
	}
	transform(input, false)
	transform(output, false)
	var peakPower float64
	for _, value := range input {
		peakPower = max(peakPower, norm(value))
	}
	for i, value := range input {
		output[i] *= cmplx.Conj(value) / complex(norm(value)+peakPower*.0002, 0)
	}
	transform(output, true)
	peak := 0
	for i := 1; i < Rate/8; i++ {
		if norm(output[i]) > norm(output[peak]) {
			peak = i
		}
	}
	var direct, tail, noise float64
	for i := max(0, peak-Rate/1000); i < peak+Rate/125; i++ {
		direct += norm(output[i])
	}
	for i := peak + Rate/125; i < peak+Rate/4; i++ {
		tail += norm(output[i])
	}
	for i := fftSize - Rate/4; i < fftSize-Rate/125; i++ {
		noise += norm(output[i])
	}
	if direct < noise*.5 || direct < 1e-7 {
		return RoomProfile{}, failed
	}
	return RoomProfile{
		DelayMs:          float64(peak) * 1000 / Rate,
		DirectToReverbDB: 10 * math.Log10(direct/max(tail, direct/10000)),
		Source:           "sweep",
		QualityOK:        true,
	}, nil
}

// MeasureRoomArray performs 4-microphone acoustic deconvolution, room low-frequency
// EQ estimation against baseline, AEC delay + early IR extraction, and per-mic
// hardware health checks from a multi-channel 16 kHz capture (suitable for pleasant
// musical startup chimes as well as sweeps).
func MeasureRoomArray(capture []int16, stride, mics int, baseline map[string]float64) (RoomProfile, [4][]float32, error) {
	var earlyIRs [4][]float32
	failed := errors.New("no repeatable acoustic response from microphone array and playback reference")
	if stride < mics+2 || mics < 1 || mics > 4 {
		return RoomProfile{}, earlyIRs, failed
	}
	frames := len(capture) / stride
	if frames < Rate {
		return RoomProfile{}, earlyIRs, failed
	}
	fftSize := 65536
	for fftSize < frames && fftSize < 131072 {
		fftSize <<= 1
	}
	if frames > fftSize {
		frames = fftSize
	}

	ref := make([]float64, frames)
	var refMean float64
	refIdx := stride - 2
	for i := 0; i < frames; i++ {
		row := i * stride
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
		return RoomProfile{}, earlyIRs, failed
	}

	refFFT := make([]complex128, fftSize)
	for i, v := range ref {
		refFFT[i] = complex(v, 0)
	}
	transform(refFFT, false)
	halfN := fftSize/2 + 1
	px := make([]float64, halfN)
	var peakPower float64
	for k := 0; k < halfN; k++ {
		p := norm(refFFT[k])
		px[k] = p
		if p > peakPower {
			peakPower = p
		}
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
		bands    map[string]float64
		ir       []float64
	}
	meas := make([]chMeas, mics)
	bandCenters := []struct {
		key string
		hz  float64
	}{
		{"62", 62.5},
		{"125", 125},
		{"250", 250},
		{"500", 500},
		{"1000", 1000},
	}
	thirdOct := math.Pow(2, 1.0/6.0)
	freqStep := float64(Rate) / float64(fftSize)

	for ch := 0; ch < mics; ch++ {
		mic := make([]float64, frames)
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

		micFFT := make([]complex128, fftSize)
		for i, v := range mic {
			micFFT[i] = complex(v, 0)
		}
		transform(micFFT, false)

		// Noise-floor MMSE Wiener deconvolution.
		reg := max(2.0*minVar*float64(frames), 1e-8*peakPower)
		hFFT := make([]complex128, fftSize)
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

		// Causal 256 ms IR window for band-level estimation (rejects out-of-window noise).
		const irWin = 4096
		winFFT := make([]complex128, fftSize)
		irCopy := make([]float64, irWin)
		for i := 0; i < irWin && i < fftSize; i++ {
			v := real(hFFT[i])
			irCopy[i] = v
			winFFT[i] = complex(v, 0)
		}
		transform(winFFT, false)

		bands := make(map[string]float64, len(bandCenters))
		for _, bc := range bandCenters {
			k0 := max(1, int(math.Floor((bc.hz/thirdOct)/freqStep)))
			k1 := min(halfN-1, int(math.Ceil((bc.hz*thirdOct)/freqStep)))
			var num, den float64
			for k := k0; k <= k1; k++ {
				w := px[k] / (px[k] + reg)
				w *= w
				num += norm(winFFT[k]) * w
				den += w
			}
			if den > 1e-18 {
				bands[bc.key] = 10 * math.Log10(num/den+1e-18)
			}
		}

		// Energy-weighted Welch coherence over 55 - 2000 Hz.
		syy := make([]float64, cohN/2+1)
		sxy := make([]complex128, cohN/2+1)
		for fIdx, xw := range refFrames {
			off := cohLo + fIdx*cohHop
			buf := make([]complex128, cohN)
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
			bands:    bands,
			ir:       irCopy,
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

	health := make([]MicHealth, mics)
	var healthyIdx []int
	var cohSum, drrSum float64
	for i, m := range meas {
		relGain := m.directDB - medGain
		delayDiff := math.Abs(m.delayMs - medDelay)
		status := "ok"
		switch {
		case m.directDB < -75 || relGain < -10.0 || m.coh < 0.35:
			status = "fault"
		case relGain < -3.5 || relGain > 4.5 || delayDiff > 0.5 || m.noiseDB > -42.0 || m.clipped > 20:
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
	if len(healthyIdx) == 0 {
		return RoomProfile{}, earlyIRs, failed
	}
	avgCoh := cohSum / float64(len(healthyIdx))
	avgDRR := drrSum / float64(len(healthyIdx))
	qualityOK := len(healthyIdx) >= min(3, mics) && avgCoh >= 0.70

	// Average relative band response (normalized to 500 Hz) across healthy mics.
	bandsRel := make(map[string]float64, len(bandCenters))
	for _, bc := range bandCenters {
		var sum float64
		count := 0
		for _, idx := range healthyIdx {
			v, ok1 := meas[idx].bands[bc.key]
			r, ok2 := meas[idx].bands["500"]
			if ok1 && ok2 {
				sum += v - r
				count++
			}
		}
		if count > 0 {
			bandsRel[bc.key] = round2(sum / float64(count))
		}
	}

	if len(baseline) == 0 {
		baseline = DefaultS1BaselineDB
	}
	roomEQ := ComputeRoomEQ(bandsRel, baseline, avgCoh)

	// Extract 128-tap aligned early IR per mic for PlaybackEcho warm-start.
	preDelay := max(0, int(math.Round(medDelay*float64(Rate)/1000.0))-12)
	for ch := 0; ch < mics && ch < 4; ch++ {
		if health[ch].Status == "fault" {
			continue
		}
		ir := make([]float32, echoTaps)
		for t := 0; t < echoTaps; t++ {
			src := preDelay + t
			if src >= 0 && src < len(meas[ch].ir) {
				ir[t] = float32(meas[ch].ir[src])
			}
		}
		earlyIRs[ch] = ir
	}

	return RoomProfile{
		DelayMs:          round3(medDelay),
		DirectToReverbDB: round2(avgDRR),
		Coherence:        round3(avgCoh),
		BandsDB:          bandsRel,
		RoomEQHalfDB:     roomEQ,
		Mics:             health,
		QualityOK:        qualityOK,
	}, earlyIRs, nil
}

// ComputeRoomEQ derives safe, bounded half-dB compensation for the 10-band user EQ
// ({31, 62, 125, 250, 500, 1000, 2000, 4000, 8000, 16000} Hz) from measured relative
// band levels versus an open-table baseline.
// Physical protection rules for CMCC-S1:
//   - 31 Hz: never boosted (0 dB), small enclosure has no useful sub output.
//   - 62 / 125 / 250 Hz: main boundary/desk compensation, asymmetric clamp [-6.0, +2.5] dB.
//   - 500 Hz: reference anchor (0 dB).
//   - >= 1000 Hz: 0 dB (near-field top mics do not reflect listening-position treble).
func ComputeRoomEQ(measured, baseline map[string]float64, coherence float64) [10]int {
	var curve [10]int
	if coherence < 0.70 || len(measured) == 0 || len(baseline) == 0 {
		return curve
	}
	// Smooth confidence weight: ramps from 0.6 at coh=0.70 to 1.0 at coh>=0.90.
	weight := min(1.0, max(0.6, 0.6+(coherence-0.70)/0.20*0.4))
	bandIndex := []struct {
		key     string
		idx     int
		minDB   float64
		maxDB   float64
		deadDB  float64
		damping float64
	}{
		{"62", 1, -6.0, 2.5, 0.8, 0.75},
		{"125", 2, -6.0, 2.5, 0.8, 0.80},
		{"250", 3, -5.0, 2.0, 0.8, 0.75},
	}
	for _, b := range bandIndex {
		m, okM := measured[b.key]
		r, okR := baseline[b.key]
		if !okM || !okR {
			continue
		}
		delta := m - r // positive => room boosted this band => cut it
		if math.Abs(delta) < b.deadDB {
			continue
		}
		comp := -delta * b.damping * weight
		comp = max(b.minDB, min(b.maxDB, comp))
		curve[b.idx] = int(math.Round(comp * 2.0)) // half-dB units
	}
	return curve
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

func norm(value complex128) float64 {
	return real(value)*real(value) + imag(value)*imag(value)
}

func transform(data []complex128, inverse bool) {
	count := len(data)
	shift := bits.UintSize - bits.TrailingZeros(uint(count))
	for i := range data {
		reverse := int(bits.Reverse(uint(i)) >> shift)
		if i < reverse {
			data[i], data[reverse] = data[reverse], data[i]
		}
	}
	sign := -1.0
	if inverse {
		sign = 1
	}
	for length := 2; length <= count; length *= 2 {
		step := cmplx.Rect(1, sign*2*math.Pi/float64(length))
		for start := 0; start < count; start += length {
			rotation := complex(1, 0)
			for j := 0; j < length/2; j++ {
				left, right := start+j, start+j+length/2
				b := rotation * data[right]
				data[left], data[right] = data[left]+b, data[left]-b
				rotation *= step
			}
		}
	}
	if inverse {
		for i := range data {
			data[i] /= complex(float64(count), 0)
		}
	}
}
