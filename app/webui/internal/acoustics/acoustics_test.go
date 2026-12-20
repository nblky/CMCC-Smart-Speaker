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

func TestS1DirectionAtLowCaptureGain(t *testing.T) {
	const frames = 636
	positions := [][2]float64{{0, .035}, {.035, 0}, {0, -.035}, {-.035, 0}}
	pcm := make([]int16, frames*4)
	for deg := 0; deg < 360; deg += 15 {
		sin, cos := math.Sincos(float64(deg) * math.Pi / 180)
		for i := range frames {
			for mic, pos := range positions {
				at := (float64(i)/Rate + (pos[0]*sin+pos[1]*cos)/343) * 2 * math.Pi
				pcm[i*4+mic] = int16(math.Round(48*math.Sin(310*at) + 18*math.Sin(940*at) + 12*math.Sin(1810*at)))
			}
		}
		if _, ok := Direction(pcm, 4, positions); ok {
			t.Fatal("fixture should be below the original differential energy threshold")
		}
		got, ok := S1Direction(pcm, positions)
		if !ok || math.Abs(math.Remainder(got-float64(deg), 360)) > 15 {
			t.Fatalf("from %d°, direction = %.0f°, valid %v", deg, got, ok)
		}
	}
	for i := range pcm {
		pcm[i] /= 4
	}
	if _, ok := S1Direction(pcm, positions); ok {
		t.Fatal("accepted a coherent signal below the noise floor")
	}
	random := rand.New(rand.NewSource(71))
	for range 100 {
		for i := range pcm {
			pcm[i] = int16(random.Intn(128) - 64)
		}
		if _, ok := S1Direction(pcm, positions); ok {
			t.Fatal("independent microphone noise returned a direction")
		}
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

func TestSixMicrophoneCalibrationUsesOnlyTheMicrophoneSlots(t *testing.T) {
	const stride, count, frames = 8, 6, Rate
	// Coordinates in samples, deliberately wired out of physical order.
	points := [count][2]int{{-2, -1}, {2, -1}, {0, 2}, {-2, 1}, {2, 1}, {0, -2}}
	random := rand.New(rand.NewSource(31))
	voice := make([]int16, frames+10)
	for i := range voice {
		voice[i] = int16(random.Intn(8000) - 4000)
	}
	var geometry [count][2]float64
	for axis := 0; axis < 2; axis++ {
		pcm := make([]int16, frames*stride)
		for i := 0; i < frames; i++ {
			for channel, p := range points {
				pcm[i*stride+channel] = voice[i+5+p[axis]]
			}
			pcm[i*stride+6], pcm[i*stride+7] = 24000, -24000
		}
		got, ok := MeasureAxis(pcm, stride, count)
		if !ok {
			t.Fatal("failed to calibrate axis", axis)
		}
		for channel, p := range points {
			want := float64(p[axis]-points[0][axis]) * 343 / Rate
			if math.Abs(want-got[channel]) > .003 {
				t.Fatalf("axis %d channel %d: got %f want %f", axis, channel, got[channel], want)
			}
			geometry[channel][axis] = got[channel]
		}
	}
	pcm := make([]int16, 640*stride)
	for i := range 640 {
		for ch, p := range points {
			pcm[i*stride+ch] = voice[i+5-p[0]]
		}
	}
	angle, ok := Direction(pcm, stride, geometry[:])
	if !ok || math.Abs(angle-270) > 10 {
		t.Fatalf("left-side voice: angle %.1f valid %t", angle, ok)
	}
	if _, ok := MeasureAxis(make([]int16, frames*stride), stride, count); ok {
		t.Fatal("accepted silence")
	}
}
