// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"sync"
)

const maxBandHalfDB = 40

var speakerMu sync.Mutex

func setSpeakerBand(name string, db int) error {
	// gainN accepts absolute half-dB units. slotN is the older integer offset API.
	base := [...]int{-10, -12, -26, -8, -8, 3}
	absolute := strings.HasPrefix(name, "gain")
	if absolute {
		name = "slot" + strings.TrimPrefix(name, "gain")
	}
	// First three positions preserve settings from the original three-tone UI.
	index, ok := map[string]int{"bass": 0, "mid": 1, "treble": 2, "slot1": 3, "slot2": 4, "slot4": 5, "slot5": 6, "slot6": 7, "slot7": 8}[name]
	modeSetting := (name == "enabled" || name == "profile") && (db == 0 || db == 1)
	reset := name == "factory" && db == 0
	if (!ok && !reset && !modeSetting) || (absolute && (!ok || db < -maxBandHalfDB || db > maxBandHalfDB)) || (!absolute && (db < -6 || db > 6)) {
		return fmt.Errorf("invalid speaker EQ band or gain")
	}
	speakerMu.Lock()
	defer speakerMu.Unlock()
	raw, err := panel("state")
	if err != nil {
		return err
	}
	var state struct {
		EQ     []int
		PEQ    []float64
		EQMode *int
	}
	if json.Unmarshal(raw, &state) != nil || len(state.EQ) != 3 || len(state.PEQ) != 6 || state.EQMode == nil {
		return fmt.Errorf("speaker EQ unavailable")
	}
	var values [10]int
	copy(values[:3], state.EQ)
	for i, offset := range state.PEQ {
		values[3+i] = int(offset * 2)
	}
	values[9] = *state.EQMode
	format := func(v [10]int) string {
		var fields []string
		for _, db := range v {
			fields = append(fields, strconv.Itoa(db))
		}
		return "v2 " + strings.Join(fields, " ")
	}
	old := format(values)
	const enabled, custom = 1, 2
	switch name {
	case "factory": // Explicit reset, also discard the stored custom curve.
		values = [10]int{}
		values[9] = enabled
	case "enabled":
		values[9] = values[9]&custom | db
	case "profile":
		values[9] = values[9]&enabled | (db * custom)
	default:
		if values[9]&custom == 0 {
			// Editing the factory curve starts from the values displayed.
			clear(values[:9])
		}
		if index >= 3 {
			if absolute {
				db -= base[index-3]
			} else {
				db = max(-maxBandHalfDB-base[index-3], min(maxBandHalfDB-base[index-3], db*2))
			}
		}
		values[index] = db
		values[9] |= custom
	}
	next := format(values)
	if next == old {
		return nil
	}
	if _, err := panel("speaker-peq " + next); err != nil {
		return err
	}
	if err := saveSettingAt(receiverDir, "speaker.eq", []byte(next+"\n")); err != nil {
		_, restoreErr := panel("speaker-peq " + old)
		if restoreErr != nil {
			return fmt.Errorf("saving EQ failed: %v; restoring EQ failed: %w", err, restoreErr)
		}
		return err
	}
	return nil
}
