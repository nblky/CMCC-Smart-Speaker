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

func TestMeasureRoomArrayAndComputeRoomEQ(t *testing.T) {
	const stride, mics = 10, 4
	const totalFrames = Rate * 4
	// Build a pleasant multi-tone musical test signal covering 62..2000 Hz.
	ref := make([]float64, totalFrames)
	freqs := []float64{62.5, 125, 250, 500, 1000, 1500}
	for i := Rate / 4; i < totalFrames-Rate/2; i++ {
		env := 1.0
		if i < Rate/4+800 {
			env = float64(i-Rate/4) / 800.0
		} else if i > totalFrames-Rate/2-800 {
			env = float64(totalFrames-Rate/2-i) / 800.0
		}
		var s float64
		for _, f := range freqs {
			s += math.Sin(2 * math.Pi * f * float64(i) / Rate)
		}
		ref[i] = env * s * 1800.0
	}
	// Simulate 4 mics: ch0..2 healthy at delay 46 samples (2.875 ms), ch3 dead/faulty.
	const delay = 46
	capture := make([]int16, totalFrames*stride)
	rng := rand.New(rand.NewSource(7))
	for i := 0; i < totalFrames; i++ {
		r := int16(ref[i])
		capture[i*stride+8] = r
		capture[i*stride+9] = r
		for ch := 0; ch < mics; ch++ {
			var v float64
			if ch < 3 && i >= delay {
				v = 0.45 * ref[i-delay]
				if i >= delay+400 {
					v += 0.08 * ref[i-delay-400]
				}
			}
			v += rng.NormFloat64() * 8.0
			capture[i*stride+ch] = int16(max(-32768.0, min(32767.0, v)))
		}
	}
	profile, earlyIRs, err := MeasureRoomArray(capture, stride, mics, DefaultS1BaselineDB)
	if err != nil {
		t.Fatalf("MeasureRoomArray failed: %v", err)
	}
	if !profile.QualityOK {
		t.Fatalf("expected QualityOK=true, got %+v", profile)
	}
	if math.Abs(profile.DelayMs-2.875) > 0.25 {
		t.Fatalf("delay = %.3f ms, want ~2.875 ms", profile.DelayMs)
	}
	if len(profile.Mics) != 4 || profile.Mics[3].Status != "fault" {
		t.Fatalf("expected mic 3 fault, got %+v", profile.Mics)
	}
	for ch := 0; ch < 3; ch++ {
		if profile.Mics[ch].Status != "ok" {
			t.Fatalf("expected mic %d ok, got %+v", ch, profile.Mics[ch])
		}
		if len(earlyIRs[ch]) != echoTaps {
			t.Fatalf("expected earlyIR[%d] length %d, got %d", ch, echoTaps, len(earlyIRs[ch]))
		}
	}
	if len(earlyIRs[3]) != 0 {
		t.Fatalf("faulty mic 3 should not produce earlyIR")
	}

	// Verify ComputeRoomEQ clamps, 31 Hz protection, and >=1000 Hz untouched.
	base := map[string]float64{"62": -5, "125": -1, "250": 4, "500": 0, "1000": -3}
	boomy := map[string]float64{"62": 5, "125": 4, "250": 8, "500": 0, "1000": 5}
	eq := ComputeRoomEQ(boomy, base, 0.95)
	if eq[0] != 0 {
		t.Fatalf("31 Hz must be locked to 0, got %d", eq[0])
	}
	if eq[1] != -12 || eq[2] >= 0 || eq[3] >= 0 {
		t.Fatalf("expected bass cut clamped to -6 dB (-12 half-dB), got %+v", eq)
	}
	for i := 4; i < 10; i++ {
		if eq[i] != 0 {
			t.Fatalf("band %d must remain 0, got %d", i, eq[i])
		}
	}
	// Low coherence must disable compensation.
	if zero := ComputeRoomEQ(boomy, base, 0.50); zero != [10]int{} {
		t.Fatalf("low coherence should yield zero EQ, got %+v", zero)
	}
}

func TestPlaybackEchoConfigureWarmStartAndPreDelay(t *testing.T) {
	var e PlaybackEcho
	var ir [4][]float32
	for ch := 0; ch < 4; ch++ {
		ir[ch] = make([]float32, echoTaps)
		ir[ch][12] = 0.5 // Direct path at preDelay + 12 = 46 samples (2.875 ms)
	}
	e.Configure(2.875, ir)
	if e.preDelay != 34 {
		t.Fatalf("preDelay = %d, want 34", e.preDelay)
	}
	if e.warmTarget != 12 {
		t.Fatalf("warmTarget = %d, want 12", e.warmTarget)
	}

	// Feed pure playback echo delayed by 46 samples; residual should drop sharply after pre-delay fills.
	const period = 160
	const total = 20 * period
	rng := rand.New(rand.NewSource(17))
	ref := make([]int16, total)
	for i := range ref {
		ref[i] = int16(rng.Intn(16000) - 8000)
	}
	var out [period * 4]int16
	var lastRes, lastMic float64
	for p := 0; p < 20; p++ {
		in := make([]int16, period*10)
		for i := 0; i < period; i++ {
			idx := p*period + i
			in[i*10+8] = ref[idx]
			in[i*10+9] = ref[idx]
			if idx >= 46 {
				v := int16(float32(ref[idx-46]) * 0.5)
				for ch := 0; ch < 4; ch++ {
					in[i*10+ch] = v
				}
			}
		}
		speech := e.Cancel(in, out[:])
		if p == 19 {
			if speech {
				t.Fatalf("pure playback echo falsely triggered speech after warm-start")
			}
			for i := 0; i < period; i++ {
				lastMic += float64(in[i*10]) * float64(in[i*10])
				lastRes += float64(out[i*4]) * float64(out[i*4])
			}
		}
	}
	if lastRes >= lastMic*0.02 {
		t.Fatalf("expected >17 dB echo cancellation, residual/mic = %.4f", lastRes/lastMic)
	}
}

func TestCoveredMicrophoneRejectsFingerRubbingNoise(t *testing.T) {
	const stride, mics = 10, 4
	const frames = Rate * 2
	pcm := make([]int16, frames*stride)
	rng := rand.New(rand.NewSource(23))
	for i := Rate / 10; i < frames-Rate/10; i++ {
		// Uncovered speech: rich 1.5–3 kHz components.
		voice := 1200*math.Sin(2*math.Pi*1600*float64(i)/Rate) +
			900*math.Sin(2*math.Pi*2400*float64(i)/Rate) +
			500*math.Sin(2*math.Pi*3200*float64(i)/Rate)
		// Strong low-frequency finger-rubbing rumble (< 200 Hz) on the covered channel 2!
		rub := 4500 * math.Sin(2*math.Pi*110*float64(i)/Rate)
		for ch := 0; ch < mics; ch++ {
			v := voice + rng.NormFloat64()*30
			if ch == 2 {
				v = 0.25*voice + rub + rng.NormFloat64()*30
			}
			pcm[i*stride+ch] = int16(max(-32768.0, min(32767.0, v)))
		}
	}
	got, ok := CoveredMicrophone(pcm, stride, mics)
	if !ok || got != 2 {
		t.Fatalf("CoveredMicrophone = %d, ok = %v; want ch 2 despite loud 110 Hz finger rub", got, ok)
	}
	// When no channel is covered, must reject.
	for i := 0; i < frames; i++ {
		pcm[i*stride+2] = pcm[i*stride+0]
	}
	if got, ok := CoveredMicrophone(pcm, stride, mics); ok {
		t.Fatalf("uncovered uniform signal accepted as channel %d", got)
	}
}
