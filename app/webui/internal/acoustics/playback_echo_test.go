// SPDX-License-Identifier: GPL-2.0-only
package acoustics

import (
	"math"
	"math/rand"
	"testing"
)

func TestPlaybackEchoPreservesDiagonalDirection(t *testing.T) {
	const period, delay = 160, 42
	const expected = 225.0
	const warmup, quiet, talk = 80, 20, 32
	random := rand.New(rand.NewSource(93))
	var excitation [3][]float64
	for channel := range excitation {
		excitation[channel] = make([]float64, (warmup+quiet+talk)*period+2*delay)
		for sample := 1; sample < len(excitation[channel]); sample++ {
			excitation[channel][sample] = .7*excitation[channel][sample-1] + random.Float64() - .5
		}
	}
	positions := [][2]float64{{0, .035}, {.035, 0}, {0, -.035}, {-.035, 0}}
	angle := expected * math.Pi / 180
	var filter PlaybackEcho
	var data [period * 10]int16
	var residual [period * 4]int16
	var accepted int
	var analysis []int16
	for frame := 0; frame < warmup+quiet+talk; frame++ {
		for row := range period {
			sample := frame*period + row + delay
			data[row*10+8] = int16(7200 * excitation[0][sample])
			data[row*10+9] = int16(4600 * excitation[1][sample])
			for channel, pos := range positions {
				value := 3100*excitation[0][sample-delay+channel] + 2200*excitation[1][sample-delay+3-channel]
				if frame >= warmup+quiet {
					offset := float64(sample) + (pos[0]*math.Sin(angle)+pos[1]*math.Cos(angle))*Rate/343
					index := int(offset)
					fraction := offset - float64(index)
					value += 1300 * ((1-fraction)*excitation[2][index] + fraction*excitation[2][index+1])
				}
				data[row*10+channel] = int16(value)
			}
		}
		voice := filter.Cancel(data[:], residual[:])
		if frame < warmup+quiet && voice {
			t.Fatalf("playback alone accepted as speech in period %d", frame)
		}
		if voice {
			accepted++
			analysis = append(analysis, residual[:]...)
		}
	}
	if accepted < 16 {
		t.Fatalf("only %d speech periods accepted", accepted)
	}
	got, ok := Direction(analysis, 4, positions)
	if !ok || math.Abs(math.Remainder(got-expected, 360)) > 15 {
		t.Fatalf("from %.0f°, direction = %.0f°, valid %v", expected, got, ok)
	}
}
