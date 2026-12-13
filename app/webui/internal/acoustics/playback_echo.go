// SPDX-License-Identifier: GPL-2.0-only
package acoustics

const echoTaps = 128 // 8 ms at 16 kHz, covering the S1's direct echo and early reflections.

// PlaybackEcho subtracts the two render references independently from each S1
// microphone. This keeps the microphones' relative arrival times for direction
// estimation. It consumes one 10 ms ALSA period at a time.
type PlaybackEcho struct {
	reference  [2][2 * echoTaps]float32
	weights    [4][2][echoTaps]float32
	next       int
	power      float64
	background float64
	trained    int
	speech     bool
}

// Cancel takes the S1's ten-slot PCM and writes four interleaved residuals.
// The return value indicates residual energy above the expected playback echo.
func (e *PlaybackEcho) Cancel(input, output []int16) bool {
	const stride, microphones = 10, 4
	const floor = 32 * 32 * microphones
	var predictionPower, residualPower float64
	adapt := float32(1)
	if e.speech {
		// Keep tracking changes in the music while limiting updates from speech.
		adapt = .30
	}
	for i := 0; i < len(output)/microphones; i++ {
		row := input[i*stride : i*stride+stride]
		e.next = (e.next - 1) & (echoTaps - 1)
		for channel := range e.reference {
			x := float32(row[8+channel])
			old := e.reference[channel][e.next]
			e.reference[channel][e.next] = x
			e.reference[channel][e.next+echoTaps] = x
			e.power += float64(x)*float64(x) - float64(old)*float64(old)
		}
		left := e.reference[0][e.next : e.next+echoTaps]
		right := e.reference[1][e.next : e.next+echoTaps]
		step := float32(.25 / (e.power + echoTaps*floor))
		for mic := range e.weights {
			w := &e.weights[mic]
			var prediction float32
			for tap := range left {
				prediction += left[tap]*w[0][tap] + right[tap]*w[1][tap]
			}
			difference := float32(row[mic]) - prediction
			if i%2 == 0 {
				update := adapt * step * difference
				for tap := range left {
					w[0][tap] += update * left[tap]
					w[1][tap] += update * right[tap]
				}
			}
			output[i*microphones+mic] = int16(min(32767, max(-32768, difference)))
			predictionPower += float64(prediction) * float64(prediction)
			residualPower += float64(difference) * float64(difference)
		}
	}

	minimum := float64(len(output) / microphones * floor)
	ratio := residualPower / (predictionPower + minimum)
	if e.trained == 0 {
		e.background = ratio
	}
	if e.trained < 50 {
		e.trained++
		e.background += .12 * (ratio - e.background)
		return false
	}
	e.speech = residualPower > minimum && ratio > max(.08, e.background*3)
	if !e.speech {
		e.background += .04 * (ratio - e.background)
	}
	return e.speech
}
