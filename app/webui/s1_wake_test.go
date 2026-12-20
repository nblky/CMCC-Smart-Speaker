// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"reflect"
	"testing"
	"time"

	"cmcc-speaker/webui/internal/acoustics"
)

func TestS1KeywordSelection(t *testing.T) {
	const model = "h 1\né 2\nm 3\niáo 4\nx 5\nīng 6\nt 7"
	a := s1WakeWord{"和苗和苗", "he2 miao2 he2 miao2"}
	b := s1WakeWord{"星河听听", "xing1 he2 ting1 ting1"}
	for _, words := range [][]s1WakeWord{{a}, {b}, {a, b}} {
		encoded, err := compileS1Wake(words, model)
		if err != nil || !reflect.DeepEqual(parseS1Wake(encoded), words) {
			t.Fatalf("%q %v", encoded, err)
		}
		if len(words) == 2 && encoded != "h é m iáo h é m iáo @和苗和苗\nx īng h é t īng t īng @星河听听" {
			t.Fatal(encoded)
		}
	}
	for _, bad := range [][]s1WakeWord{nil, {a, a}, {a, b, a}, {a, {"禾苗禾苗", a.Pinyin}}, {{"和苗@苗", a.Pinyin}}, {{"和苗和苗", "he2 miao2 he2 /:5"}}, {{b.Label, "xing1 he2 ting1"}}, {{"星河", "xing1 he2"}}, {{"星河听听", "xing1 he2 ting1 ting2"}}} {
		if _, err := compileS1Wake(bad, model); err == nil {
			t.Fatal(bad)
		}
	}
}

func TestS1MicWithoutVerboseProcFS(t *testing.T) {
	if s1MicrophoneStatus(true, false) != "capturing" || s1MicrophoneStatus(false, true) != "ready" || s1MicrophoneStatus(false, false) != "absent" {
		t.Fatal("PCM status")
	}
	old, previous := model, cmccArray.last
	t.Cleanup(func() { model, cmccArray.last = old, previous })
	model = "CMCC-S1"
	cmccArray.last = time.Now()
	if microphoneStatus() != "capturing" {
		t.Fatal("missing fresh array")
	}
}

func TestS1RoomOutlierAndLightFallback(t *testing.T) {
	typical := acoustics.RoomProfile{DelayMs: 2.5, DirectToReverbDB: 3}
	result := medianRoom([]acoustics.RoomProfile{{DelayMs: 80, DirectToReverbDB: -30}, typical, {DelayMs: 2, DirectToReverbDB: 5}})
	if result != typical {
		t.Fatal(result)
	}
	rgb := [3]int{0, 52, 64}
	if got := s1VoiceLights(rgb, nil); got != ([12][3]int{0: rgb, 4: rgb, 8: rgb}) {
		t.Fatal(got)
	}
	for i := 0; i < 360; i++ {
		angle := float64(i)
		frame := s1VoiceLights(rgb, &angle)
		lit := 0
		for _, v := range frame {
			if v != ([3]int{}) {
				lit++
			}
		}
		if i%90 == 0 {
			left := (i/30 + 5) % 12
			if frame[left] != rgb || frame[(left+1)%12] != rgb || frame[(left+11)%12] != frame[(left+2)%12] || frame[(left+2)%12][2] != 16 {
				t.Fatal("mic not centered", i, frame)
			}
		}
		if lit < 3 || lit > 4 {
			t.Fatal(i, frame)
		}
	}
}

func TestS1DirectionAtChime(t *testing.T) {
	now := time.Now()
	var h cmccDirectionHistory
	for i := range 4 {
		h.add(cmccDirectionFrame{at: now.Add(time.Duration(i-4) * 40 * time.Millisecond), power: 1, angle: 90, valid: true})
	}
	h.startS1Playback(now)
	if _, ok := h.direction(now); ok {
		t.Fatal("pre-chime direction leaked into idle preview")
	}
	if angle, ok := h.listeningDirection(now.Add(50 * time.Millisecond)); !ok || angle != 90 {
		t.Fatalf("lost speaker at playback edge: %.1f, %v", angle, ok)
	}
	if _, ok := h.listeningDirection(now.Add(120 * time.Millisecond)); ok {
		t.Fatal("stale chime direction")
	}
	h.suppressUntil(now.Add(100 * time.Millisecond))
	if _, ok := h.listeningDirection(now.Add(50 * time.Millisecond)); ok {
		t.Fatal("direction survived suppression")
	}
}

func TestS1RingTail(t *testing.T) {
	now := time.Now()
	a := 0.
	tail := s1VoiceTail{frame: s1VoiceLights([3]int{0, 52, 64}, &a), until: now.Add(s1FadeDuration)}
	prev := 65
	for i := 0; i <= 16; i++ {
		f, on := tail.fade(now.Add(time.Duration(i) * 50 * time.Millisecond))
		if on != (i < 16) || f[5] != f[6] || f[5][2] > prev || (i == 16 && f[5][2] != 0) {
			t.Fatal(i, f)
		}
		prev = f[5][2]
	}
}
