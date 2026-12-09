// SPDX-License-Identifier: GPL-2.0-only
package acoustics

import (
	"math"
	"math/rand"
	"testing"
)

func TestDirectionUsesClockwiseMicrophoneGeometry(t *testing.T) {
	random := rand.New(rand.NewSource(9))
	const frames = 640
	source := make([]float64, frames+16)
	for i := range source {
		source[i] = (random.Float64() - .5) * 1800
		if i > 0 {
			source[i] += .6 * source[i-1]
		}
	}
	positions := [][2]float64{{0, .035}, {.035, 0}, {0, -.035}, {-.035, 0}}
	for _, expected := range []float64{0, 90, 180, 270} {
		data := make([]int16, frames*len(positions))
		angle := expected * math.Pi / 180
		for sample := 0; sample < frames; sample++ {
			for mic, point := range positions {
				offset := float64(sample+5) + (point[0]*math.Sin(angle)+point[1]*math.Cos(angle))*Rate/343
				index := int(offset)
				weight := offset - float64(index)
				data[sample*len(positions)+mic] = int16((1-weight)*source[index] + weight*source[index+1])
			}
		}
		got, ok := Direction(data, len(positions), positions)
		if !ok || math.Abs(math.Remainder(got-expected, 360)) > 10 {
			t.Fatalf("from %.0f°, direction = %.0f°, valid %v", expected, got, ok)
		}
	}
	if _, ok := Direction(make([]int16, frames*4), 4, positions); ok {
		t.Fatal("silence returned a direction")
	}
}

func TestRoomUsesRecordedReference(t *testing.T) {
	input := append(make([]int16, Rate/4), Sweep()...)
	mic := make([]int16, len(input))
	for i, sample := range input[:len(input)-1000] {
		mic[i+64] += sample / 3
		mic[i+1000] += sample / 12
	}
	got, err := MeasureRoom(mic, input)
	if err != nil || math.Abs(got.DelayMs-4) > .25 || got.DirectToReverbDB < 8 || got.DirectToReverbDB > 16 {
		t.Fatalf("room measurement %+v, %v", got, err)
	}
	if _, err := MeasureRoom(mic, make([]int16, len(input))); err == nil {
		t.Fatal("accepted a missing playback reference")
	}
}

func TestNearMicrophoneIgnoresBriefInterference(t *testing.T) {
	const stride = 10
	pcm := make([]int16, Rate*2*stride)
	for i := Rate / 8; i < Rate; i++ {
		phase := math.Sin(2 * math.Pi * 560 * float64(i) / Rate)
		pcm[i*stride] = int16(800 * phase)
		pcm[i*stride+1] = int16(1100 * phase)
		pcm[i*stride+2] = int16(1600 * phase)
		pcm[i*stride+3] = int16(710 * phase)
		if i < Rate/8+Rate/25 {
			pcm[i*stride+3] *= 3
		}
	}
	got, ok := NearMicrophone(pcm, stride, 4)
	if !ok || got != 2 {
		t.Fatalf("near microphone = %d, valid %v", got, ok)
	}
	for i := 0; i < len(pcm); i += stride {
		pcm[i+1] = pcm[i+2]
		pcm[i+3] = pcm[i+2]
	}
	if _, ok := NearMicrophone(pcm, stride, 4); ok {
		t.Fatal("accepted a recording without a dominant channel")
	}
}
