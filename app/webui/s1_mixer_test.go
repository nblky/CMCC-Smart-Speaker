// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"bytes"
	"encoding/binary"
	"strings"
	"testing"
	"time"
)

func TestS1BootFrame(t *testing.T) {
	for _, test := range []struct {
		data    []byte
		initial int
		want    [4]byte
		mic     bool
	}{
		{nil, 0, [4]byte{}, false},
		{[]byte(`{"percent":60,"micMuted":true,"mediaMuted":true}`), 19, [4]byte{60, 0, 1, 19}, true},
		{[]byte(`{"percent":41,"step":5,"level":99}`), 0, [4]byte{41, 5, 0, 0}, false},
		{[]byte(`{"percent":-1,"step":-1,"micMuted":true}`), -1, [4]byte{}, true},
		{[]byte(`{"percent":257,"step":257,"micMuted":true}`), 257, [4]byte{}, true},
		{[]byte(`{"percent":100,"step":12,"mediaMuted":true}`), 100, [4]byte{100, 12, 1, 100}, false},
		{[]byte(`{"percent":"bad","micMuted":false}`), 0, [4]byte{}, true},
		{[]byte(`null`), 0, [4]byte{}, true}, {[]byte{}, 0, [4]byte{}, true},
		{[]byte(`{"micMuted":false`), 0, [4]byte{}, true},
	} {
		got, mic := s1BootFrame(test.data, test.initial)
		if !bytes.Equal(got, append([]byte{'B'}, test.want[:]...)) || mic != test.mic {
			t.Errorf("%q: frame=%v mic=%t", test.data, got, mic)
		}
	}
}

func TestS1MediaFrame(t *testing.T) {
	state := cmccAudioState{Percent: 40, MediaMuted: true, MicMuted: true}
	for i, name := range []string{"web", "sserverd", "tr-volume", "socket", "airplay", "bluetooth", "esphome", "sendspin"} {
		for _, cmd := range []struct {
			action    string
			op, value byte
		}{{"volume-percent", 'V', 100}, {"volume", 'S', 11}, {"media-mute", 'M', 0}} {
			got, err := s1MediaFrame(state, cmd.action, int(cmd.value), volumeOrigin{name: name})
			if err != nil || !bytes.Equal(got, []byte{'P', 40, 1, byte(i + 1), cmd.op, cmd.value, 0, 0, 0, 0}) {
				t.Errorf("%s %s: %v %v", name, cmd.action, got, err)
			}
		}
	}
	for _, key := range []struct {
		name      string
		direction int
		code      byte
		ms        uint32
	}{{"key-114", -1, 114, 55}, {"key-115", 1, 115, 0x1020304}} {
		frame, err := s1MediaFrame(state, "volume-step", key.direction, volumeOrigin{key.name, time.Duration(key.ms) * time.Millisecond})
		if err != nil || len(frame) != 10 || !bytes.Equal(frame[:6], []byte{'P', 40, 1, key.code, 'K', 0}) || binary.LittleEndian.Uint32(frame[6:]) != key.ms {
			t.Fatalf("%v %v", frame, err)
		}
	}
	for _, bad := range []struct {
		action, source string
		value          int
		ms             time.Duration
	}{
		{"volume-step", "key-115", 1, 54}, {"volume-step", "key-114", 1, 55}, {"volume-step", "key-115", -1, 55},
		{"volume-step", "key-115", 1, 1 << 32}, {"volume-step", "tr-volume", 1, 70}, {"volume-step", "web", 1, 0},
		{"volume-percent", "key-115", 42, 0}, {"volume-percent", "web", 42, 55}, {"volume-percent", "unknown", 42, 0},
		{"volume-percent", "web", -1, 0}, {"volume-percent", "socket", 257, 0}, {"media-mute", "sserverd", 2, 0},
		{"volume", "web", 12, 0}, {"mic", "web", 0, 0}, {"state", "socket", 0, 0},
	} {
		if _, err := s1MediaFrame(state, bad.action, bad.value, volumeOrigin{bad.source, bad.ms * time.Millisecond}); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
}

func TestS1MediaReply(t *testing.T) {
	for _, mute := range []bool{true, false} {
		for percent := 1; percent <= 100; percent++ {
			want := cmccAudioState{Percent: percent, Step: cmccVolumeStep(percent), MediaMuted: mute, MicMuted: !mute}
			want.Level = want.audiblePercent()
			frame := []byte{'+', byte(want.Level), byte(percent), byte(want.Step), s1Flag(mute)}
			if got, err := s1MediaReply(frame, !mute); err != nil || want != got {
				t.Fatalf("%v -> %+v %v", frame, got, err)
			}
		}
	}
	for _, bad := range [][]byte{nil, {'-'}, {'+', 40, 40, 5}, {'+', 40, 40, 5, 0, 0}, {'-', 40, 40, 5, 0}, {'+', 0, 0, 0, 1}, {'+', 101, 101, 12, 0}, {'+', 40, 40, 5, 2}, {'+', 40, 40, 4, 0}, {'+', 1, 40, 5, 1}, {'+', 0, 40, 5, 0}} {
		if _, err := s1MediaReply(bad, false); err == nil {
			t.Errorf("accepted reply %v", bad)
		}
	}
}

func TestS1RustHistory(t *testing.T) {
	makeRow := func(source, before, after, failed byte, held uint32) []byte {
		row := make([]byte, 16)
		binary.LittleEndian.PutUint64(row, 1001)
		binary.LittleEndian.PutUint32(row[8:], held)
		copy(row[12:], []byte{source, before, after, failed})
		return row
	}
	data := []byte{'+', 4}
	data = append(data, makeRow(2, 24, 24, 1, 0)...)
	data = append(data, makeRow(3, 24, 33, 0, 0)...)
	data = append(data, makeRow(132, 0, 0, 0, 0)...)
	data = append(data, makeRow(115, 33, 42, 0, 33000)...)
	var h s1AudioTrace
	if err := h.decodeRust(data); err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	h.report(&b)
	const prefix = "1970-01-01T00:00:01.001Z "
	want := prefix + "sserverd level=24->24 result=failed\n" + prefix + "tr-volume level=24->33\n" + prefix + "voice=speaking\n" + prefix + "key-115 held_ms=33000 level=33->42\n"
	if b.String() != want {
		t.Fatal(b.String())
	}
	for _, bad := range [][]byte{nil, {'-', 0}, {'+', 1}, {'+', 0, 0}, data[:len(data)-16], append([]byte{'+', 33}, make([]byte, 33*16)...), append(data, []byte("secret")...)} {
		if new(s1AudioTrace).decodeRust(bad) == nil {
			t.Errorf("accepted invalid snapshot of %d bytes", len(bad))
		}
	}
	for _, row := range [][]byte{makeRow(0, 1, 2, 0, 0), makeRow(10, 1, 2, 0, 0), makeRow(134, 0, 0, 0, 0), makeRow(128, 1, 0, 0, 0), makeRow(129, 0, 0, 1, 0), makeRow(115, 1, 2, 0, 54), makeRow(3, 1, 2, 0, 55), makeRow(2, 24, 25, 1, 0), makeRow(1, 24, 24, 2, 0), makeRow(3, 101, 1, 0, 0), makeRow(3, 1, 101, 0, 0), bytes.Repeat([]byte{255}, 16)} {
		if new(s1AudioTrace).decodeRust(append([]byte{'+', 1}, row...)) == nil {
			t.Errorf("accepted invalid row %v", row)
		}
	}
}

func TestS1SatelliteMedia(t *testing.T) {
	for key, label := range map[byte]string{'E': "esphome", 'S': "sendspin"} {
		for _, cmd := range []struct {
			op     byte
			value  byte
			action string
		}{
			{'V', 0, "volume-percent"}, {'V', 100, "volume-percent"}, {'M', 0, "media-mute"}, {'M', 1, "media-mute"},
		} {
			frame := []byte{'L', '1', key, cmd.op, cmd.value}
			action, value, origin, err := s1SatelliteMedia(frame)
			if err != nil || action != cmd.action || value != int(cmd.value) || origin.name != label || origin.held != 0 {
				t.Fatalf("%v -> %s %d %+v %v", frame, action, value, origin, err)
			}
		}
	}
	for _, frame := range []string{"", "L1S", "L1EK0", "L1SM\x02", "L1SVe", "L1AV1", "L2EV1", "L1EV12", "L1EM1", "L1Em1"} {
		if _, _, _, err := s1SatelliteMedia([]byte(frame)); err == nil {
			t.Errorf("accepted %q", frame)
		}
	}
}
