// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"errors"
	"fmt"
	"math"
	"os"

	"cmcc-speaker/webui/internal/acoustics"
)

// Keep the actual impulse response and channel diagnostics from the median
// delay take. Never apply coefficients measured at a different offset.
func combineS1Room(rounds []acoustics.RoomProfile) (acoustics.RoomProfile, error) {
	if len(rounds) != 3 {
		return acoustics.RoomProfile{}, errors.New("incomplete sweep sequence")
	}
	room := medianRoom(rounds)
	for _, r := range rounds {
		if r.Array == nil || !r.Array.QualityOK || r.Array.Coherence < .70 {
			return acoustics.RoomProfile{}, errors.New("weak sweep coherence")
		}
		if r.DelayMs == room.DelayMs && (room.Array == nil || room.Array.Coherence < r.Array.Coherence) {
			room.Array, room.EarlyIR = r.Array, r.EarlyIR
		}
	}
	// Require two consistent sweeps on the same three physical channels.
	var stable [4]int
	for _, r := range rounds {
		for i, m := range r.Array.Mics {
			if m.Status != "fault" && math.Abs(m.DelayMs-room.DelayMs) <= .5 {
				stable[i]++
			}
		}
	}
	health := *room.Array
	working := 0
	for i, n := range stable {
		if n >= 2 && health.Mics[i].Status != "fault" {
			working++
		} else if health.Mics[i].Status == "ok" {
			health.Mics[i].Status = "degraded"
		}
	}
	if working < 3 {
		return acoustics.RoomProfile{}, errors.New("inconsistent microphone delays")
	}
	room.Array = &health
	return room, nil
}

// Only the calibrated stereo wake FIR consumes this offset. The speech APM
// still receives synchronous capture and reference frames.
func publishS1Echo(profile cmccAcousticProfile) {
	if model != "CMCC-S1" || !rustMixer {
		return
	}
	delay := 0
	if profile.RoomRounds == 3 {
		delay = profile.Room.ReferenceOffset()
	}
	if err := saveSettingAt("/run", "cmcc-wake-offset", []byte{byte(delay)}); err != nil {
		fmt.Fprintln(os.Stderr, "wake reference offset:", err)
	}
}
