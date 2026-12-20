// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"encoding/binary"
	"strings"
	"testing"
)

func TestS1Focus(t *testing.T) {
	for _, c := range []struct {
		prev   int
		states [5]string
		want   int
	}{
		{0, [5]string{}, 0},
		{1, [5]string{"", "paused", "playing", "paused", "paused"}, 2},
		{2, [5]string{"", "paused", "paused", "paused", "paused"}, 6},
		{6, [5]string{"", "paused", "paused", "playing", "paused"}, 3},
		{3, [5]string{"", "paused", "paused", "paused", "paused"}, 7},
		{7, [5]string{"", "paused", "paused", "paused", "playing"}, 4},
	} {
		if got := s1Focus(c.prev, c.states); got != c.want {
			t.Fatalf("%+v got %d", c, got)
		}
	}
}
func TestS1TransportPacket(t *testing.T) {
	for _, c := range []struct {
		target, code byte
		valid        bool
	}{
		{1, 'P', true}, {6, 'R', true}, {3, 'S', true}, {8, 'S', true}, {0, 'D', true}, {0, 'U', true},
		{2, 'R', false}, {7, 'P', false}, {0, 'P', false}, {1, 'U', false}, {9, 'S', false}, {2, 'X', false},
	} {
		frame := []byte{'T', '1', c.target, c.code, 0, 0, 0, 0, 0, 0, 0, 0}
		binary.LittleEndian.PutUint64(frame[4:], 2000)
		code, target, at := s1TransportPacket(frame, 2070, 1000)
		if c.valid != (code != 0) || c.valid && (target != int(c.target) || at != 2000 || c.code != code) {
			t.Fatal(c)
		}
		for _, tc := range [][2]uint64{{2000, 2000}, {2751, 1000}, {1999, 1000}} {
			if code, _, _ := s1TransportPacket(frame, tc[0], tc[1]); code != 0 {
				t.Fatal(tc)
			}
		}
		if c.target == 0 {
			if code, _, _ := s1TransportPacket(frame, 2050, 1900); code != 0 {
				t.Fatal("fast second step")
			}
		}
		for _, bad := range [][]byte{frame[:11], append(frame, 0), append([]byte("V1"), frame[2:]...)} {
			if code, _, _ := s1TransportPacket(bad, 2070, 1000); code != 0 {
				t.Fatal(bad)
			}
		}
	}
}
func TestS1PlaybackRouting(t *testing.T) {
	prev := s1Target.Load()
	defer s1Target.Store(prev)
	for id, name := range s1SourcesByID[1:4] {
		s1Target.Store(uint32(id + 1))
		receivers := map[string]receiver{"airplay": {State: "paused"}, "dlna": {State: "paused"}, "bluetooth": {State: "paused"}}
		for _, tc := range []struct {
			state string
			cmd   byte
			want  string
		}{
			{"playing", 'P', "Pause"}, {"paused", 'R', "Play"}, {"paused", 'S', "Stop"},
		} {
			receivers[name] = receiver{State: tc.state}
			source, cmd := voicePlayback(tc.cmd, musicStatus{State: "paused"}, receivers)
			if source != name || cmd != tc.want {
				t.Fatal(name, tc, source, cmd)
			}
		}
	}
}
func TestAudioHintsPrivacy(t *testing.T) {
	got := audioLogHints("ERROR: A2DP codec codec failed alice@private\nD-Bus denied ERROR\nGStreamer: warning: XRUN\ncodec connected")
	if !strings.Contains(got, "a2dp_lines=1") || !strings.Contains(got, "codec_lines=1") || !strings.Contains(got, "xrun_lines=1") || strings.Contains(got, "alice") {
		t.Fatal(got)
	}
}
