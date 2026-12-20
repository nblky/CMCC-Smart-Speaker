//go:build linux && s1acoustics

// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"bytes"
	"cmcc-speaker/webui/internal/acoustics"
	"context"
	"math"
	"os"
	"strconv"
	"testing"
	"time"
)

// Run only in a disposable container with a fake voice PID and aplay.
// No ALSA device or real microphone stream is used.
func TestS1RoomSequence(t *testing.T) {
	if !exists("/.dockerenv") || os.Getenv("S1_SYNTHETIC") != "1" || !exists("/fixture/aplay") {
		t.Skip("requires isolated fixture")
	}
	t.Setenv("PATH", "/fixture:/usr/bin:/bin")
	model = "CMCC-S1"
	configDir = t.TempDir()
	if err := os.WriteFile("/run/cmcc-ha/voice.pid", []byte(strconv.Itoa(os.Getpid())), 0600); err != nil {
		t.Fatal(err)
	}
	if cmccVoicePhase() != "idle" {
		t.Fatal("missing mock assistant")
	}
	cmccArray.profile.Orientation = [4]int{-1, -1, -1, -1}
	run := func(action func() error, input [][]int16) error {
		cmccArray.Lock()
		cmccArray.last = time.Now()
		cmccArray.Unlock()
		done := make(chan error, 1)
		go func() { done <- action() }()
		deadline := time.After(6 * time.Second)
		var last chan []int16
		for {
			select {
			case err := <-done:
				if len(input) != 0 {
					t.Fatalf("missing captures: %v", err)
				}
				return err
			case <-deadline:
				t.Fatal("timeout")
			case <-time.After(time.Millisecond):
				cmccArray.Lock()
				q := cmccArray.record
				cmccArray.last = time.Now()
				cmccArray.Unlock()
				if q != nil && q != last {
					if len(input) == 0 {
						t.Fatal("unexpected round")
					}
					q <- input[0]
					last = q
					input = input[1:]
				}
			}
		}
	}
	sweep := func(delay int) []int16 {
		capture := make([]int16, 3*acoustics.Rate*10)
		for i, v := range acoustics.Sweep() {
			row := (i + 4000) * 10
			capture[row+8], capture[row+9] = v, v
			for ch := 0; ch < 4; ch++ {
				capture[row+delay*10+ch] += v / 3
				capture[row+1000*10+ch] += v / 12
			}
		}
		return capture
	}
	if err := run(calibrateCMCCRoom, [][]int16{sweep(64), sweep(160), sweep(62)}); err != nil {
		t.Fatal(err)
	}
	if cmccArray.profile.RoomRounds != 3 || math.Abs(cmccArray.profile.Room.DelayMs-4) > .25 {
		t.Fatal(cmccArray.profile.Room)
	}
	old := read(configDir + "/acoustics.json")
	if err := run(calibrateCMCCRoom, [][]int16{sweep(70), make([]int16, 3*acoustics.Rate*10)}); err == nil || old != read(configDir+"/acoustics.json") {
		t.Fatal("invalid sweep replaced prior calibration")
	}
	plays, _ := os.ReadFile("/run/plays")
	if bytes.Count(plays, []byte("sweep")) != 5 || cmccArray.roomRound != 0 || cmccArray.record != nil {
		t.Fatal("incomplete cleanup")
	}
	if matches, _ := os.ReadDir("/run/cmcc-ha-data"); len(matches) != 1 {
		t.Fatal("sweep file left behind")
	}
	t.Log("three sweeps, median delay, missing reference rollback and cleanup OK")
	order := [4]int{3, 1, 0, 2}
	for i, ch := range order {
		pcm := make([]int16, 2*acoustics.Rate*10)
		for j := 0; j < 2*acoustics.Rate; j++ {
			pcm[10*j+ch] = int16(1100 * math.Sin(float64(j)*.2))
		}
		if err := run(func() error { return calibrateCMCCOrientation(i) }, [][]int16{pcm}); err != nil {
			t.Fatal(err)
		}
	}
	if cmccArray.profile.Orientation != order || !validCMCCOrientation(order) {
		t.Fatal(cmccArray.profile)
	}
	saved := cmccArray.profile
	if err := restoreS1Calibration(saved, false); err == nil {
		t.Fatal("silent overwrite")
	}
	if err := resetS1Orientation(); err != nil || validCMCCOrientation(cmccArray.profile.Orientation) || read(configDir+"/acoustics.json") != old {
		t.Fatal("reset changed room profile")
	}
	t.Log("four-channel orientation, independent reset OK")
	measurementMu.Lock()
	err := restoreS1Calibration(saved, true)
	measurementMu.Unlock()
	if err == nil {
		t.Fatal("replaced during measurement")
	}
	if err := restoreS1Calibration(saved, true); err != nil {
		t.Fatal(err)
	}
	if cmccArray.profile.Orientation != order || cmccArray.profile.RoomRounds != 3 || read(configDir+"/acoustics.json") == old {
		t.Fatal("snapshot not applied")
	}
	after, _ := os.ReadFile("/run/plays")
	if !bytes.Equal(plays, after) {
		t.Fatal("restore played a sweep")
	}
	t.Log("snapshot persistence, overwrite protection, measurement lock, no playback OK")

	// The wizard never persists partial or ambiguous results.
	baseline := read(configDir + "/acoustics.json")
	var id string
	try := func(step, covered int) error {
		pcm := make([]int16, 2*acoustics.Rate*10)
		for i := range 2 * acoustics.Rate {
			x := 2 * math.Pi * float64(i) / acoustics.Rate
			v := 900*math.Sin(1500*x) + 500*math.Sin(2400*x)
			for ch := range 4 {
				pcm[10*i+ch] = int16(v)
				if ch == covered {
					pcm[10*i+ch] = int16(v*.15 + 3200*math.Sin(110*x))
				}
			}
		}
		return run(func() error {
			got, e := s1CoverStep(context.Background(), id, step)
			if e == nil {
				id = got
			}
			return e
		}, [][]int16{pcm})
	}
	if err := try(0, 1); err == nil {
		t.Fatal("accepted obstructed baseline")
	}
	if err := try(0, -1); err != nil {
		t.Fatal(err)
	}
	if err := try(1, 2); err != nil {
		t.Fatal(err)
	}
	if err := try(2, 2); err == nil {
		t.Fatal("duplicate channel")
	}
	if _, err := s1CoverStep(context.Background(), id, -1); err != nil {
		t.Fatal(err)
	}
	if _, err := s1CoverStep(context.Background(), id, 2); err == nil {
		t.Fatal("cancelled session still active")
	}
	want := [4]int{2, 0, 3, 1}
	for i, ch := range []int{-1, 2, 0, 3, 1} {
		if err := try(i, ch); err != nil {
			t.Fatal(i, err)
		}
		if read(configDir+"/acoustics.json") != baseline {
			t.Fatal("partial save")
		}
	}
	if err := try(5, 1); err == nil || read(configDir+"/acoustics.json") != baseline {
		t.Fatal("missing release check")
	}
	if err := try(5, -1); err != nil || cmccArray.profile.Orientation != want || cmccArray.profile.Room != saved.Room {
		t.Fatal("commit", err, cmccArray.profile)
	}
	t.Log("cover baseline, duplicate rejection, cancel, four positions, release and independent room profile OK")
}
