// SPDX-License-Identifier: GPL-2.0-only
package acoustics

import (
	"math"
	"slices"
)

const Rate = 16000

// Direction estimates the azimuth clockwise from the positive Y axis.
// The coordinates are in metres and are in the same order as the PCM.
func Direction(pcm []int16, stride int, positions [][2]float64) (float64, bool) {
	angle, _, ok := direction(pcm, stride, positions, 16)
	return angle, ok
}

// S1Direction takes the four smoothed microphone channels. Speech at the S1's
// capture gain can have a first-difference RMS well below 16 PCM counts.
// Reject quiet windows before doing the more expensive pair correlations.
func S1Direction(pcm []int16, positions [][2]float64) (float64, bool) {
	angle, _, ok := S1Bearing(pcm, positions)
	return angle, ok
}

// S1Bearing also exposes a normalized peak score for diagnostics.
func S1Bearing(pcm []int16, positions [][2]float64) (float64, float64, bool) {
	const mics = 4
	if len(positions) != mics || len(pcm)%mics != 0 {
		return 0, 0, false
	}
	var energy int64
	for _, sample := range pcm {
		energy += int64(sample) * int64(sample)
	}
	if energy <= int64(len(pcm))*16*16 {
		return 0, 0, false
	}
	return direction(pcm, mics, positions, 4)
}

func direction(pcm []int16, stride int, positions [][2]float64, minDeltaRMS float64) (float64, float64, bool) {
	frames := len(pcm) / stride
	if frames < 128 || len(positions) < 3 || len(positions) > stride {
		return 0, 0, false
	}
	const sectors = 72
	var scores [sectors]float64
	var pairs int
	for left := range positions {
		for right := left + 1; right < len(positions); right++ {
			dx := (positions[right][0] - positions[left][0]) * Rate / 343
			dy := (positions[right][1] - positions[left][1]) * Rate / 343
			maxLag := int(math.Ceil(math.Hypot(dx, dy)))
			if maxLag == 0 || maxLag > 32 {
				continue
			}
			var correlation [67]float64
			var best float64
			for lag := -maxLag; lag <= maxLag; lag++ {
				var cross, energyA, energyB float64
				for i := maxLag + 1; i < frames-maxLag; i++ {
					a := float64(pcm[i*stride+left]) - float64(pcm[(i-1)*stride+left])
					j := i + lag
					b := float64(pcm[j*stride+right]) - float64(pcm[(j-1)*stride+right])
					cross += a * b
					energyA += a * a
					energyB += b * b
				}
				if min(energyA, energyB) > float64(frames)*minDeltaRMS*minDeltaRMS {
					value := cross / math.Sqrt(energyA*energyB)
					correlation[lag+maxLag] = value
					best = max(best, value)
				}
			}
			if best < .28 {
				continue
			}
			pairs++
			for sector := range scores {
				angle := float64(sector) * (2 * math.Pi / sectors)
				delay := float64(maxLag) - dx*math.Sin(angle) - dy*math.Cos(angle)
				index := int(delay)
				fraction := delay - float64(index)
				scores[sector] += correlation[index]*(1-fraction) + correlation[index+1]*fraction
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
		if min(distance, sectors-distance) >= sectors/8 && scores[best]-score < .08*float64(pairs) {
			return 0, 0, false
		}
	}
	score := scores[best] / float64(pairs)
	return float64(best) * (360.0 / sectors), min(1, score), score >= .32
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
