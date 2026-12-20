// SPDX-License-Identifier: GPL-2.0-only
package acoustics

import (
	"errors"
	"math"
	"math/bits"
	"math/cmplx"
)

const SweepFrames = Rate + Rate/2

type RoomProfile struct {
	Array *ArrayHealth `json:"array,omitempty"`
	// Early impulse responses live only in RAM until restart.
	EarlyIR          *[4][]float32 `json:"-"`
	DelayMs          float64       `json:"delayMs"`
	DirectToReverbDB float64       `json:"directToReverbDb"`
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
	}, nil
}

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
