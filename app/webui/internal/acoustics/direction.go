// SPDX-License-Identifier: GPL-2.0-only
package acoustics

import (
	"math"
	"math/cmplx"
	"slices"
)

const Rate = 16000

func fftInPlace(a []complex128, invert bool) {
	n := len(a)
	for i, j := 1, 0; i < n; i++ {
		bit := n >> 1
		for ; j&bit != 0; bit >>= 1 {
			j ^= bit
		}
		j ^= bit
		if i < j {
			a[i], a[j] = a[j], a[i]
		}
	}
	dir := -2.0
	if invert {
		dir = 2.0
	}
	for length := 2; length <= n; length <<= 1 {
		ang := dir * math.Pi / float64(length)
		wlen := complex(math.Cos(ang), math.Sin(ang))
		half := length >> 1
		for i := 0; i < n; i += length {
			w := complex(1, 0)
			for k := 0; k < half; k++ {
				u := a[i+k]
				v := a[i+k+half] * w
				a[i+k] = u + v
				a[i+k+half] = u - v
				w *= wlen
			}
		}
	}
	if invert {
		scale := complex(1/float64(n), 0)
		for i := range a {
			a[i] *= scale
		}
	}
}

// Direction estimates the azimuth clockwise from the positive Y axis.
// The coordinates are in metres and are in the same order as the PCM.
func Direction(pcm []int16, stride int, positions [][2]float64) (float64, bool) {
	angle, _, ok := DirectionWithConfidence(pcm, stride, positions)
	return angle, ok
}

// DirectionWithConfidence estimates the azimuth clockwise from the positive Y
// axis together with the mean regularized GCC-PHAT SRP confidence across active
// microphone pairs.
func DirectionWithConfidence(pcm []int16, stride int, positions [][2]float64) (float64, float64, bool) {
	frames := len(pcm) / stride
	mics := len(positions)
	if frames < 128 || mics < 3 || mics > stride || mics > 8 {
		return 0, 0, false
	}

	const fftN = 512
	win := 128
	if frames >= 512 {
		win = 512
	} else if frames >= 256 {
		win = 256
	}
	hop := win / 2
	starts := make([]int, 0, 1+(frames-win)/hop+1)
	for st := 0; st+win <= frames; st += hop {
		starts = append(starts, st)
	}
	if starts[len(starts)-1] != frames-win {
		starts = append(starts, frames-win)
	}

	hann := make([]float64, win)
	for i := range hann {
		hann[i] = 0.5 * (1 - math.Cos(2*math.Pi*float64(i)/float64(win-1)))
	}

	const (
		kLo     = 250 * fftN / Rate
		kHi     = 3600 * fftN / Rate
		numBins = kHi - kLo + 1
	)
	var chEnergy [8]float64
	numPairs := mics * (mics - 1) / 2
	crossAcc := make([][]complex128, numPairs)
	for p := range crossAcc {
		crossAcc[p] = make([]complex128, numBins)
	}

	var spec [8][fftN]complex128
	for _, st := range starts {
		for ch := 0; ch < mics; ch++ {
			var sum float64
			for i := 0; i < win; i++ {
				sum += float64(pcm[(st+i)*stride+ch])
			}
			mean := sum / float64(win)
			buf := spec[ch][:]
			clear(buf)
			var en float64
			for i := 0; i < win; i++ {
				v := float64(pcm[(st+i)*stride+ch]) - mean
				en += v * v
				buf[i] = complex(v*hann[i], 0)
			}
			chEnergy[ch] += en / float64(win)
			fftInPlace(buf, false)
		}
		pairIdx := 0
		for l := 0; l < mics; l++ {
			for r := l + 1; r < mics; r++ {
				acc := crossAcc[pairIdx]
				xl, xr := spec[l][:], spec[r][:]
				for idx, k := 0, kLo; k <= kHi; idx, k = idx+1, k+1 {
					acc[idx] += xr[k] * cmplx.Conj(xl[k])
				}
				pairIdx++
			}
		}
	}
	invWins := 1.0 / float64(len(starts))
	for ch := 0; ch < mics; ch++ {
		chEnergy[ch] *= invWins
	}

	const sectors = 72
	var scores [sectors]float64
	var pairs int
	var gBuf [fftN]complex128
	var mags [numBins]float64
	var corr [67]float64

	pairIdx := 0
	for l := 0; l < mics; l++ {
		for r := l + 1; r < mics; r++ {
			acc := crossAcc[pairIdx]
			pairIdx++
			if min(chEnergy[l], chEnergy[r]) < 16*16 {
				continue
			}
			dx := (positions[r][0] - positions[l][0]) * Rate / 343
			dy := (positions[r][1] - positions[l][1]) * Rate / 343
			ml := int(math.Ceil(math.Hypot(dx, dy))) + 1
			if ml <= 1 || ml > 32 {
				continue
			}
			var sumMag float64
			for idx, c := range acc {
				m := cmplx.Abs(c)
				mags[idx] = m
				sumMag += m
			}
			meanMag := sumMag / float64(numBins)
			if meanMag < 1e-6 {
				continue
			}
			eps := 0.10 * meanMag
			clear(gBuf[:])
			var wsum float64
			for idx, k := 0, kLo; k <= kHi; idx, k = idx+1, k+1 {
				mag := mags[idx]
				denom := mag + eps
				wsum += mag / denom
				g := acc[idx] / complex(denom, 0)
				gBuf[k] = g
				gBuf[fftN-k] = cmplx.Conj(g)
			}
			if wsum < 1e-6 {
				continue
			}
			fftInPlace(gBuf[:], true)
			scale := float64(fftN) / (2.0 * wsum)
			best := -1.0
			for lag := -ml; lag <= ml; lag++ {
				val := real(gBuf[(lag+fftN)%fftN]) * scale
				corr[lag+ml] = val
				if val > best {
					best = val
				}
			}
			if best < 0.25 {
				continue
			}
			pairs++
			for sector := range scores {
				ang := float64(sector) * (2 * math.Pi / sectors)
				d := -dx*math.Sin(ang) - dy*math.Cos(ang)
				ix := int(math.Floor(d))
				fr := d - float64(ix)
				if ix+ml >= 0 && ix+1+ml < len(corr) {
					scores[sector] += corr[ix+ml]*(1-fr) + corr[ix+1+ml]*fr
				}
			}
		}
	}
	if pairs < 3 {
		return 0, 0, false
	}
	best := 0
	for sector, score := range scores {
		if score > scores[best] {
			best = sector
		}
	}
	for sector, score := range scores {
		distance := max(sector, best) - min(sector, best)
		if min(distance, sectors-distance) >= sectors/6 && scores[best]-score < .045*float64(pairs) {
			return 0, 0, false
		}
	}
	confidence := scores[best] / float64(pairs)
	return float64(best) * (360.0 / sectors), confidence, confidence >= 0.25
}

// NearMicrophone identifies the channel dominating the clearest voiced
// windows of a recording made close to one microphone hole.
func NearMicrophone(pcm []int16, stride, microphones int) (int, bool) {
	const width = Rate / 25
	type window struct {
		channel int
		energy  float64
	}
	if stride < microphones || microphones < 2 || microphones > 8 {
		return 0, false
	}
	var windows []window
	var peak float64
	for start := 1; start+width <= len(pcm)/stride; start += width {
		var power [8]float64
		for sample := start; sample < start+width; sample++ {
			for channel := 0; channel < microphones; channel++ {
				diff := float64(pcm[sample*stride+channel]) - float64(pcm[(sample-1)*stride+channel])
				power[channel] += diff * diff
			}
		}
		first, second := 0., 0.
		channel := 0
		for i, value := range power[:microphones] {
			if value > first {
				channel = i
				second, first = first, value
			} else {
				second = max(second, value)
			}
		}
		peak = max(peak, first)
		if first >= 1.25*second {
			windows = append(windows, window{channel, first})
		}
	}
	var votes [8]int
	for _, candidate := range windows {
		if candidate.energy >= max(peak*.12, width*24*24) {
			votes[candidate.channel]++
		}
	}
	best, total := 0, 0
	for channel, count := range votes[:microphones] {
		total += count
		if count > votes[best] {
			best = channel
		}
	}
	return best, votes[best] >= 3 && votes[best]*3 >= total*2
}

// CoveredMicrophone identifies which microphone hole is covered by a fingertip
// while the user speaks naturally from arm's length. It applies a 2nd-order
// 1000 Hz Butterworth high-pass filter so low-frequency (< 300 Hz) fingertip
// rubbing noise is rejected, then detects the channel whose 1–6 kHz voice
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

// MeasureAxis estimates each microphone's projected position relative to channel
// zero from a far-field voice on a known axis. A positive projection reaches
// that microphone earlier than the same wavefront reaches channel zero.
func MeasureAxis(pcm []int16, stride, microphones int) ([]float64, bool) {
	const width, maxLag = 320, 12
	if stride < microphones || microphones < 3 {
		return nil, false
	}
	result := make([]float64, microphones)
	for ch := 1; ch < microphones; ch++ {
		var delays []float64
		for start := 0; start+width <= len(pcm)/stride; start += width {
			var scores [2*maxLag + 1]float64
			best := 0
			for lag := -maxLag; lag <= maxLag; lag++ {
				var aa, bb, ab float64
				for i := maxLag + 1; i < width-maxLag; i += 2 {
					a, b := (start+i)*stride, (start+i+lag)*stride+ch
					x := float64(pcm[a]) - .85*float64(pcm[a-stride])
					y := float64(pcm[b]) - .85*float64(pcm[b-stride])
					aa += x * x
					bb += y * y
					ab += x * y
				}
				if min(aa, bb) > width*35*35/2 {
					scores[maxLag+lag] = ab / math.Sqrt(aa*bb)
				}
				if scores[maxLag+lag] > scores[best] {
					best = maxLag + lag
				}
			}
			if best == 0 || best == len(scores)-1 || scores[best] < .65 {
				continue
			}
			l, m, r := scores[best-1], scores[best], scores[best+1]
			delta := (r - l) / (2 * (2*m - l - r))
			if !math.IsNaN(delta) {
				delays = append(delays, float64(best-maxLag)+delta)
			}
		}
		if len(delays) < 15 {
			return nil, false
		}
		slices.Sort(delays)
		if delays[3*len(delays)/4]-delays[len(delays)/4] > 1 {
			return nil, false
		}
		result[ch] = -delays[len(delays)/2] * 343 / Rate
	}
	return result, true
}
