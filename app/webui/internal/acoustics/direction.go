// SPDX-License-Identifier: GPL-2.0-only
package acoustics

import "math"

const Rate = 16000

// Direction estimates the azimuth clockwise from the positive Y axis.
// The coordinates are in metres and are in the same order as the PCM.
func Direction(pcm []int16, stride int, positions [][2]float64) (float64, bool) {
	frames := len(pcm) / stride
	if frames < 128 || len(positions) < 3 || len(positions) > stride {
		return 0, false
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
				if min(energyA, energyB) > float64(frames)*16*16 {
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
		return 0, false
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
			return 0, false
		}
	}
	return float64(best) * (360.0 / sectors), scores[best] >= .32*float64(pairs)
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
