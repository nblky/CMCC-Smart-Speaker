// SPDX-License-Identifier: GPL-2.0-only
package acoustics

import "math"

const (
	echoTaps        = 128 // 8 ms at 16 kHz, covering the S1's direct echo and early reflections.
	echoPreDelayMax = 128 // Up to 8 ms of reference pre-delay alignment.
)

// PlaybackEcho subtracts the two render references independently from each S1
// microphone. This keeps the microphones' relative arrival times for direction
// estimation. It consumes one 10 ms ALSA period at a time.
type PlaybackEcho struct {
	reference  [2][2 * echoTaps]float32
	weights    [4][2][echoTaps]float32
	delayBuf   [2][echoPreDelayMax]float32
	delayPos   int
	preDelay   int
	warmTarget int
	next       int
	power      float64
	background float64
	trained    int
	speech     bool
}

// Configure sets reference pre-delay alignment from the room's measured acoustic
// delay (leaving a 12-sample = 0.75 ms safety margin before the direct peak) and
// optionally warm-starts the 4-mic FIR weights from measured early impulse responses.
func (e *PlaybackEcho) Configure(delayMs float64, earlyIR [4][]float32) {
	delaySamples := int(math.Round(delayMs*float64(Rate)/1000.0)) - 12
	if delaySamples < 0 {
		delaySamples = 0
	}
	if delaySamples > echoPreDelayMax-1 {
		delaySamples = echoPreDelayMax - 1
	}
	e.preDelay = delaySamples
	e.delayBuf = [2][echoPreDelayMax]float32{}
	e.delayPos = 0

	warmed := false
	for mic := 0; mic < 4; mic++ {
		if len(earlyIR[mic]) == 0 {
			continue
		}
		warmed = true
		for tap := 0; tap < echoTaps; tap++ {
			var v float32
			if tap < len(earlyIR[mic]) {
				// Chime calibration plays identical mono on L/R; split 0.5/0.5 across stereo ref.
				v = 0.5 * earlyIR[mic][tap]
			}
			e.weights[mic][0][tap] = v
			e.weights[mic][1][tap] = v
		}
	}
	if warmed {
		e.warmTarget = 12 // 120 ms quick settle instead of 500 ms blind training.
	} else {
		e.warmTarget = 0
	}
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
			if e.preDelay > 0 {
				e.delayBuf[channel][e.delayPos] = x
				readPos := (e.delayPos - e.preDelay + echoPreDelayMax) % echoPreDelayMax
				x = e.delayBuf[channel][readPos]
			}
			old := e.reference[channel][e.next]
			e.reference[channel][e.next] = x
			e.reference[channel][e.next+echoTaps] = x
			e.power += float64(x)*float64(x) - float64(old)*float64(old)
		}
		if e.preDelay > 0 {
			e.delayPos = (e.delayPos + 1) % echoPreDelayMax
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
	target := 50
	if e.warmTarget > 0 {
		target = e.warmTarget
	}
	if e.trained < target {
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
