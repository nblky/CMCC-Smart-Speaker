// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"encoding/json"
	"strings"
	"testing"

	"cmcc-speaker/webui/internal/acoustics"
)

func TestS1CalibrationSnapshot(t *testing.T) {
	const good = `{"microphoneMap":[3,0,1,2],"roomRounds":3,"profile":{"delayMs":2.75,"directToReverbDb":3.5},"replace":true}`
	parse := func(data string) (cmccAcousticProfile, bool, error) {
		return decodeS1Calibration(json.NewDecoder(strings.NewReader(data)))
	}
	p, replace, err := parse(good)
	if err != nil || !replace || p.RoomRounds != 3 || p.Orientation != [4]int{3, 0, 1, 2} || p.Room == nil || p.Room.DelayMs != 2.75 || p.Room.DirectToReverbDB != 3.5 {
		t.Fatal(p, err)
	}
	snapshot := strings.Replace(good, `"delayMs"`, `"array":{"qualityOk":true,"coherence":1},"delayMs"`, 1)
	restored, _, err := parse(snapshot)
	if err != nil || restored.Room.Array != nil || restored.Room.ReferenceOffset() != 0 {
		t.Fatal("snapshot trusted uploaded measurements", err)
	}
	for _, change := range [][2]string{
		{"[3,0,1,2]", "[3,0,1]"}, {"[3,0,1,2]", "[3,0,1,2,3]"}, {"[3,0,1,2]", "[3,0,1,3]"}, {"[3,0,1,2]", "[3,null,1,2]"},
		{"[3,0,1,2]", "[3,4,1,2]"}, {"2.75", "-1"}, {"2.75", "125"}, {"2.75", "1e999"}, {"2.75", "null"}, {"3.5", "41"}, {"3.5", "-101"},
		{`"delayMs":2.75,`, ""}, {`"roomRounds":3`, `"roomRounds":1`}, {`"replace"`, `"percent"`}, {`"replace"`, `"axes"`}, {`true}`, `true}{}`},
	} {
		if _, _, err := parse(strings.Replace(good, change[0], change[1], 1)); err == nil {
			t.Fatal("unexpected snapshot accepted", change)
		}
	}
}

func TestS1RoomConsistency(t *testing.T) {
	take := func(delay float64) acoustics.RoomProfile {
		a := &acoustics.ArrayHealth{QualityOK: true, Coherence: .92}
		for ch := range a.Mics {
			a.Mics[ch] = acoustics.MicHealth{Channel: ch, Status: "ok", DelayMs: delay, Coherence: .92}
		}
		return acoustics.RoomProfile{DelayMs: delay, Array: a, EarlyIR: new([4][]float32)}
	}
	rounds := []acoustics.RoomProfile{take(3), take(2.75), take(12)}
	p, err := combineS1Room(rounds)
	if err != nil || p.DelayMs != 3 || p.EarlyIR != rounds[0].EarlyIR || p.ReferenceOffset() != 36 {
		t.Fatal(p, err)
	}
	rounds[0].Array.Mics[1].Status = "fault"
	rounds[1].Array.Mics[2].Status = "fault"
	if _, err := combineS1Room(rounds); err == nil {
		t.Fatal("accepted inconsistent channels")
	}
	rounds[0] = take(4)
	if _, err := combineS1Room(rounds); err == nil {
		t.Fatal("accepted inconsistent delays")
	}
	rounds[0] = take(3)
	rounds[2].Array.QualityOK = false
	if _, err := combineS1Room(rounds); err == nil {
		t.Fatal("accepted an invalid round")
	}
}
