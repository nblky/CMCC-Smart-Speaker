// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"encoding/binary"
	"testing"
	"time"
)

func TestS1KeyFrames(t *testing.T) {
	var data [16]byte
	copy(data[:], "K1")
	binary.LittleEndian.PutUint64(data[8:], 1000)
	for _, code := range []byte{114, 115, 164, 169, 248} {
		data[3] = code
		for _, c := range []struct {
			kind   byte
			held   uint32
			now    uint64
			accept bool
		}{
			{0, 0, 1000, true}, {0, 1, 1000, false}, {1, 54, 1000, false}, {1, 55, 1000, true},
			{1, 55, 1750, true}, {1, 55, 1751, false}, {1, 55, 999, false}, {2, 55, 1000, false},
			{1, 8000, 1050, true},
		} {
			data[2] = c.kind
			binary.LittleEndian.PutUint32(data[4:], c.held)
			k, ok := decodeKeyFrame(data[:], c.now)
			if ok != c.accept || (ok && (k.code != uint16(code) || k.held != time.Duration(c.held)*time.Millisecond || k.fresh(1751))) {
				t.Fatal(c, k)
			}
		}
	}
	if _, ok := decodeKeyFrame(data[:15], 1000); ok {
		t.Fatal("short key")
	}
	if _, ok := decodeKeyFrame(append(data[:], 0), 1000); ok {
		t.Fatal("long key")
	}
	data[3] = 111
	if _, ok := decodeKeyFrame(data[:], 1000); ok {
		t.Fatal("wrong key")
	}
	if isKeyOwner(0) || isKeyOwner(1) {
		t.Fatal("invalid owner")
	}
}

func TestS1MuteContactsCannotRequestReset(t *testing.T) {
	old := model
	defer func() { model = old }()
	model = "CMCC-S1"
	for _, duration := range []time.Duration{55 * time.Millisecond, 100 * time.Millisecond, 7999 * time.Millisecond, 8 * time.Second, 8001 * time.Millisecond, time.Hour} {
		action := speakerKeyGesture(cmccKeyMicMute, duration)
		if duration < 8*time.Second && action != cmccKeyMicMute || duration >= 8*time.Second && action != 0 {
			t.Fatalf("mic held %v produced %d", duration, action)
		}
	}
	for _, order := range [][2]uint16{{248, 164}, {164, 248}, {248, 115}, {248, 248}} {
		var c cmccKeyContact
		for i := 0; i < 100; i++ {
			key := order[i%2]
			at := time.Duration(i) * 120 * time.Millisecond
			c.observe(cmccKeyEvent{code: key, at: at, value: 1})
			c.observe(cmccKeyEvent{code: key, at: at + 90*time.Millisecond})
		}
		if c.held != 90*time.Millisecond || c.key() != order[0] {
			t.Fatal(order, c)
		}
	}
	if err := requestSpeakerFactoryReset(); err == nil || err.Error() != "S1 cannot verify simultaneous play and mute keys" {
		t.Fatal("missing board guard", err)
	}
	k := s1Key{code: 248, held: 9 * time.Second}
	if event := k.trace(speakerKeyGesture(k.code, k.held)); event.held != k.held || event.name != "transport=key code=248 gesture=ignored" {
		t.Fatal(event)
	}
	model = "CMCC-SL1"
	if speakerKeyGesture(cmccKeyMicMute, 6*time.Second) != speakerKeyProvision {
		t.Fatal("SL1 provisioning")
	}
}
