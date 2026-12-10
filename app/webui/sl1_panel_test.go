// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"math"
	"testing"
	"time"
)

func TestSL1KeyRelease(t *testing.T) {
	savedModel := model
	t.Cleanup(func() { model = savedModel })
	model = "CMCC-SL1"
	pressed := make(map[uint16]time.Duration)
	for _, item := range []struct {
		event s1KeyEvent
		want  uint16
	}{
		{s1KeyEvent{time.Second, s1KeyMicMute, 0}, 0},
		{s1KeyEvent{time.Second, s1KeyMicMute, 1}, 0},
		{s1KeyEvent{2 * time.Second, s1KeyVolumeUp, 1}, 0},
		{s1KeyEvent{3 * time.Second, s1KeyVolumeUp, 0}, s1KeyVolumeUp},
		{s1KeyEvent{5 * time.Second, s1KeyMicMute, 2}, 0},
		{s1KeyEvent{9 * time.Second, s1KeyMicMute, 0}, speakerKeyProvision},
		{s1KeyEvent{10 * time.Second, s1KeyMicMute, 0}, 0},
	} {
		if got := discreteKey(pressed, item.event); got != item.want {
			t.Fatalf("%v: got %d want %d", item.event, got, item.want)
		}
	}
}

func TestSL1HoldThresholds(t *testing.T) {
	savedModel := model
	t.Cleanup(func() { model = savedModel })
	model = "CMCC-SL1"
	for _, tc := range []struct {
		key  uint16
		held time.Duration
		want uint16
	}{
		{s1KeyMicMute, 5999 * time.Millisecond, s1KeyMicMute},
		{s1KeyMicMute, 6 * time.Second, speakerKeyProvision},
		{s1KeyMicMute, 9 * time.Second, speakerKeyProvision},
		{s1KeyPlayPause, 3499 * time.Millisecond, s1KeyPlayPause},
		{s1KeyPlayPause, 3500 * time.Millisecond, s1KeyPlayPause | s1KeyHoldFlag},
	} {
		if got := speakerKeyGesture(tc.key, tc.held); got != tc.want {
			t.Errorf("held key %d for %s: got %d, want %d", tc.key, tc.held, got, tc.want)
		}
	}
}

func TestSL1BearingFit(t *testing.T) {
	legacy := s1AcousticProfile{Axes: [2][]float64{{0, .02, .06, .08, .06, .02}, {0, .035, .035, 0, -.035, -.035}}}
	samples := legacy.sl1Bearings()
	for i := 2; i < len(samples); i++ {
		x, y := math.Sincos(float64(sl1BearingAngles[i]) * math.Pi / 180)
		samples[i] = make([]float64, 6)
		for ch := range samples[i] {
			samples[i][ch] = x*legacy.Axes[1][ch] + y*legacy.Axes[0][ch]
		}
	}
	axes, err := fitSL1Bearings(samples)
	if err != nil {
		t.Fatal(err)
	}
	for i := range axes {
		for ch, v := range axes[i] {
			if math.Abs(v-legacy.Axes[i][ch]) > 1e-9 {
				t.Fatal(axes)
			}
		}
	}
	samples[2] = samples[0]
	if _, err := fitSL1Bearings(samples); err == nil {
		t.Fatal("accepted a reversed measurement")
	}
	var collinear [8][]float64
	collinear[0], collinear[2] = samples[0], samples[2]
	axes, err = fitSL1Bearings(collinear)
	if _, ok := sl1Geometry(axes); err != nil || ok {
		t.Fatal("opposite directions cannot determine the second axis")
	}
}

func TestSL1SingleLightUsesSharedMusicSettings(t *testing.T) {
	savedModel, savedMeter, savedAt := model, s1Array.music, s1Array.musicAt
	t.Cleanup(func() { model, s1Array.music, s1Array.musicAt = savedModel, savedMeter, savedAt })
	model = "CMCC-SL1"
	now := time.Now()
	s1Array.musicAt = now
	s1Array.music.Power = .01
	s1Array.music.Bands[5] = .004
	prefs := s1DefaultRing
	prefs.Visualizer = true
	level := s1IdleOrMusicLights(now, prefs, true, false)[0]
	if level[1] == 0 || level[0] != 0 || level[2] != 0 {
		t.Fatal("level", level)
	}
	prefs.Style = "spectrum"
	spectrum := s1IdleOrMusicLights(now, prefs, true, false)[0]
	if spectrum[2] <= spectrum[1] || spectrum[2] == 0 {
		t.Fatal("spectrum", spectrum)
	}
	if s1IdleOrMusicLights(now, prefs, true, true)[0] != [3]int{} {
		t.Fatal("muted playback")
	}
	if s1IdleOrMusicLights(now.Add(time.Second), prefs, true, false)[0] != [3]int{} {
		t.Fatal("expired reference")
	}
	if s1IdleOrMusicLights(now, prefs, false, false)[0] != prefs.Idle {
		t.Fatal("paused")
	}
	for i, percent := range s1GainSteps {
		if sl1LightStep(percent) != i+1 {
			t.Fatalf("key %d at %d%%", i+1, percent)
		}
	}
	if sl1LightStep(0) != 0 || sl1LightStep(1) != 1 {
		t.Fatal("low volume")
	}
}
