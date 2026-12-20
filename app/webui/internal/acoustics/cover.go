// SPDX-License-Identifier: GPL-2.0-only
package acoustics

import "math"

// Adapted from PR #1 (f0d0535).
// CoveredMicrophone identifies which microphone hole is covered by a fingertip
// while the user speaks naturally from arm's length. It applies a 2nd-order
// 1000 Hz Butterworth high-pass filter so low-frequency (< 300 Hz) fingertip
// rubbing noise is rejected, then detects the channel whose high-frequency voice
// energy drops sharply below all uncovered channels.
func CoveredMicrophone(pcm []int16, stride, microphones int) (int, bool) {
	const width = Rate / 25 // 40 ms windows
	if stride < microphones || microphones < 3 || microphones > 8 {
		return 0, false
	}
	frames := len(pcm) / stride
	if frames < width*4 {
		return 0, false
	}
	// 2nd-order Butterworth high-pass at 1000 Hz (fs = 16000 Hz).
	w0 := 2 * math.Pi * 1000.0 / float64(Rate)
	cosW := math.Cos(w0)
	alpha := math.Sin(w0) / math.Sqrt2
	a0 := 1 + alpha
	b0 := (1 + cosW) / 2 / a0
	b1 := -(1 + cosW) / a0
	b2 := b0
	a1 := -2 * cosW / a0
	a2 := (1 - alpha) / a0

	// Filter all channels into high-frequency speech energy windows.
	type biquadState struct{ x1, x2, y1, y2 float64 }
	var st [8]biquadState
	numWin := frames / width
	type winCandidate struct {
		channel int
		refPow  float64
	}
	candidates := make([]winCandidate, 0, numWin)
	var peakRef float64

	for w := 0; w < numWin; w++ {
		var power [8]float64
		base := w * width
		for i := 0; i < width; i++ {
			row := (base + i) * stride
			for ch := 0; ch < microphones; ch++ {
				x := float64(pcm[row+ch])
				s := &st[ch]
				y := b0*x + b1*s.x1 + b2*s.x2 - a1*s.y1 - a2*s.y2
				s.x2, s.x1 = s.x1, x
				s.y2, s.y1 = s.y1, y
				power[ch] += y * y
			}
		}
		// Skip first 40 ms filter settling window.
		if w == 0 {
			continue
		}
		min1Ch := 0
		min1, min2, maxP := math.Inf(1), math.Inf(1), 0.0
		for ch := 0; ch < microphones; ch++ {
			p := power[ch]
			if p > maxP {
				maxP = p
			}
			if p < min1 {
				min2 = min1
				min1 = p
				min1Ch = ch
			} else if p < min2 {
				min2 = p
			}
		}
		peakRef = max(peakRef, min2)
		// Covered channel must be at least 4 dB (2.5x power) below the quietest uncovered channel,
		// and the uncovered channels must not be wildly skewed by a near-mouth speaker.
		if min2 >= 2.5*max(min1, 1.0) && maxP <= 8.0*min2 {
			candidates = append(candidates, winCandidate{min1Ch, min2})
		}
	}

	var votes [8]int
	floor := max(peakRef*0.10, float64(width)*14*14)
	for _, c := range candidates {
		if c.refPow >= floor {
			votes[c.channel]++
		}
	}
	best, total := 0, 0
	for ch, count := range votes[:microphones] {
		total += count
		if count > votes[best] {
			best = ch
		}
	}
	return best, votes[best] >= 3 && votes[best]*3 >= total*2
}

// S1Uncovered requires voice-band activity in all four channels before
// and after the wizard. A dead channel must not pass as a blocked hole.
func S1Uncovered(pcm []int16) bool {
	const stride, width = 10, Rate / 25
	good := 0
	for start := 1; start+width <= len(pcm)/stride; start += width {
		var power [4]float64
		for i := start; i < start+width; i++ {
			for ch := range power {
				v := float64(pcm[i*stride+ch]) - float64(pcm[(i-1)*stride+ch])
				power[ch] += v * v
			}
		}
		lo, hi := power[0], power[0]
		for _, v := range power {
			lo = min(lo, v)
			hi = max(hi, v)
		}
		if lo >= width*14*14 && hi <= lo*6 {
			good++
		}
	}
	if good < 4 {
		return false
	}
	_, covered := CoveredMicrophone(pcm, stride, 4)
	return !covered
}
