// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"math"
	"testing"
	"time"
)

func TestSL1KeyRelease(t *testing.T) {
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
		{s1KeyEvent{9 * time.Second, s1KeyMicMute, 0}, s1KeyMicMute | s1KeyHoldFlag},
		{s1KeyEvent{10 * time.Second, s1KeyMicMute, 0}, 0},
	} {
		if got := discreteKey(pressed, item.event); got != item.want {
			t.Fatalf("%v: got %d want %d", item.event, got, item.want)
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
