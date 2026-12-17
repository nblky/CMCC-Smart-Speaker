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
		got, conf, ok := DirectionWithConfidence(data, len(positions), positions)
		if !ok || math.Abs(math.Remainder(got-expected, 360)) > 10 || conf <= 0.6 {
			t.Fatalf("from %.0f°, direction = %.0f°, conf = %.2f, valid %v", expected, got, conf, ok)
		}
	}
	if _, _, ok := DirectionWithConfidence(make([]int16, frames*4), 4, positions); ok {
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

func TestDirectionWithConfidenceHandlesReverberantVowelsAndRejectsAmbiguous(t *testing.T) {
	const frames = 640
	positions := [][2]float64{{0, .035}, {.035, 0}, {0, -.035}, {-.035, 0}}

	makeVowel := func(f1, f2, f3 float64) []float64 {
		out := make([]float64, frames+200)
		for i := range out {
			fi := float64(i)
			out[i] = 2000*math.Sin(2*math.Pi*f1*fi/Rate) +
				700*math.Sin(2*math.Pi*f2*fi/Rate) +
				200*math.Sin(2*math.Pi*f3*fi/Rate)
		}
		return out
	}

	renderReverb := func(src []float64, srcDeg, reflAmp, reflDeg, snrDb float64, seed int64) []int16 {
		rng := rand.New(rand.NewSource(seed))
		var sigSq float64
		for i := 0; i < frames; i++ {
			sigSq += src[i] * src[i]
		}
		noiseStd := math.Sqrt(sigSq/float64(frames)) / math.Pow(10, snrDb/20)
		a1 := srcDeg * math.Pi / 180
		a2 := reflDeg * math.Pi / 180
		const reflDelay = 4 * Rate / 1000
		pcm := make([]int16, frames*4)
		for s := 0; s < frames; s++ {
			for ch, p := range positions {
				o1 := float64(s+100) + (p[0]*math.Sin(a1)+p[1]*math.Cos(a1))*Rate/343
				i1 := int(o1)
				w1 := o1 - float64(i1)
				v := (1-w1)*src[i1] + w1*src[i1+1]
				if reflAmp > 0 {
					o2 := float64(s+100-reflDelay) + (p[0]*math.Sin(a2)+p[1]*math.Cos(a2))*Rate/343
					i2 := int(o2)
					w2 := o2 - float64(i2)
					v += reflAmp * ((1-w2)*src[i2] + w2*src[i2+1])
				}
				v += rng.NormFloat64() * noiseStd
				pcm[s*4+ch] = int16(max(-32768.0, min(32767.0, v)))
			}
		}
		return pcm
	}

	vowelPCM := renderReverb(makeVowel(500, 1100, 2600), 45, 0.5, 180, 15, 42)
	if got, conf, ok := DirectionWithConfidence(vowelPCM, 4, positions); !ok || math.Abs(math.Remainder(got-45, 360)) > 15 {
		t.Fatalf("vowel 500/1100/2600Hz got=%.1f° conf=%.3f ok=%v, want ~45°", got, conf, ok)
	}

	malePCM := renderReverb(makeVowel(300, 700, 2200), 45, 0.3, 180, 15, 43)
	if got, conf, ok := DirectionWithConfidence(malePCM, 4, positions); !ok || math.Abs(math.Remainder(got-45, 360)) > 15 {
		t.Fatalf("male vowel 300/700/2200Hz got=%.1f° conf=%.3f ok=%v, want ~45°", got, conf, ok)
	}

	mono := make([]int16, frames*4)
	src := makeVowel(500, 1100, 2600)
	for s := 0; s < frames; s++ {
		v := int16(src[s])
		mono[s*4], mono[s*4+1], mono[s*4+2], mono[s*4+3] = v, v, v, v
	}
	if got, conf, ok := DirectionWithConfidence(mono, 4, positions); ok {
		t.Fatalf("identical mono across all mics accepted: got=%.1f° conf=%.3f", got, conf)
	}

	rng := rand.New(rand.NewSource(99))
	uncorr := make([]int16, frames*4)
	for i := range uncorr {
		uncorr[i] = int16(rng.NormFloat64() * 500)
	}
	if got, conf, ok := DirectionWithConfidence(uncorr, 4, positions); ok {
		t.Fatalf("uncorrelated noise accepted: got=%.1f° conf=%.3f", got, conf)
	}
}
