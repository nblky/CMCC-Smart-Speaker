// SPDX-License-Identifier: GPL-2.0-only
package acoustics

import "math"

const PlaybackFrames = 1024

type PlaybackMeter struct {
	Power float64
	Bands [7]float64
}

var playbackWindow = func() (window [PlaybackFrames]float64) {
	for i := range window {
		window[i] = .5 - .5*math.Cos(2*math.Pi*float64(i)/PlaybackFrames)
	}
	return window
}()

// MeasurePlayback uses both reference channels. Keeping their powers separate
// avoids cancelling stereo content that has opposite polarity.
func MeasurePlayback(samples *[PlaybackFrames][2]int16) PlaybackMeter {
	var result PlaybackMeter
	var bins [PlaybackFrames]complex128
	edges := [...]int{120, 250, 500, 1000, 2000, 4000, Rate / 2}
	for channel := 0; channel < 2; channel++ {
		var mean float64
		for _, frame := range samples {
			mean += float64(frame[channel])
		}
		mean /= PlaybackFrames
		for i, frame := range samples {
			value := (float64(frame[channel]) - mean) / 32768
			result.Power += value * value / (2 * PlaybackFrames)
			bins[i] = complex(value*playbackWindow[i], 0)
		}
		if result.Power < 1e-8 {
			continue
		}
		transform(bins[:], false)
		band := 0
		for i := 2; i < PlaybackFrames/2; i++ {
			frequency := i * Rate / PlaybackFrames
			for frequency >= edges[band] {
				band++
			}
			result.Bands[band] += norm(bins[i]) / (.375 * PlaybackFrames * PlaybackFrames)
		}
	}
	return result
}
