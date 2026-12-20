// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log"
	"math"
	"math/cmplx"
	"os"
	"path/filepath"
	"sync"
)

const userEQFile = "user-eq.json"
const userEQRuntime = "/run/cmcc-user-eq"
const userEQPlugin = "/usr/lib/alsa-lib/libasound_module_pcm_cmccusereq.so"

var userEQHz = [...]int{31, 62, 125, 250, 500, 1000, 2000, 4000, 8000, 16000}

// Gains are half-decibels. Each preset is relative to the board's factory tuning.
type userCurve [len(userEQHz)]int

// Derived from the ten slider positions in QQ Music for Mac 11.11.1.
// One visible step is mapped to 1 dB in our PCM filter.
var userProfiles = map[string]userCurve{
	"factory":    {},
	"pop":        {8, 4, 0, -6, -12, -12, -6, 0, 2, 6},
	"dance":      {14, 12, 6, 0, 0, -8, -12, -12, 0, 0},
	"blues":      {6, 12, 16, 6, -4, 0, 8, 14, 18, 20},
	"classical":  {0, 0, 0, 0, 0, 0, -12, -12, -12, -16},
	"jazz":       {0, 0, 2, 8, 8, 8, 0, 2, 6, 6},
	"slow":       {10, 8, 4, 0, -4, 0, 6, 12, 14, 16},
	"electronic": {12, 10, 0, -10, -8, 0, 12, 16, 16, 14},
	"rock":       {14, 8, -8, 14, -4, 2, 10, 14, 18, 18},
	"country":    {10, 12, 4, -10, 2, 2, -10, 6, 16, 10},
	"vocal":      {-4, -2, -2, 0, 6, 8, 6, 0, 0, 2},
	// Keep the saved soft preset from ab.11 available across upgrades.
	"soft": {-2, 0, 2, 3, 2, 0, -2, -4, -4, -3},
}

type userEQSettings struct {
	Enabled       bool      `json:"enabled"`
	Profile       string    `json:"profile"`
	Custom        userCurve `json:"custom"`
	RoomEQEnabled bool      `json:"roomEnabled"`
	RoomCurve     userCurve `json:"roomCurve,omitempty"`
	Tone          [3]int    `json:"tone"`
	Boost         bool      `json:"boost"`
	Attenuation   int       `json:"attenuation"`
	Initial       int       `json:"initial"`
	KeepAlive     bool      `json:"keepAlive"`
}

var userEQMu sync.Mutex
var userEQ = userEQSettings{Enabled: true, Profile: "factory", RoomEQEnabled: true}
var userEQReady bool

func (s userEQSettings) curve() userCurve {
	if s.Profile == "custom" {
		return s.Custom
	}
	return userProfiles[s.Profile]
}

func (s userEQSettings) valid() bool {
	if _, ok := userProfiles[s.Profile]; !ok && s.Profile != "custom" {
		return false
	}
	if s.Attenuation < 0 || s.Attenuation > 30 || s.Initial < 0 || s.Initial > 100 {
		return false
	}
	for _, db := range s.Tone {
		if db < -6 || db > 6 {
			return false
		}
	}
	for _, gain := range s.Custom {
		if gain < -30 || gain > 30 {
			return false
		}
	}
	for _, gain := range s.RoomCurve {
		if gain < -16 || gain > 10 {
			return false
		}
	}
	return true
}

func (s userEQSettings) display() any {
	return map[string]any{
		"enabled": s.Enabled, "profile": s.Profile, "hz": userEQHz, "halfDB": s.curve(),
		"roomEnabled": s.RoomEQEnabled, "roomHalfDB": s.RoomCurve,
		"tone": s.Tone, "boost": s.Boost, "attenuation": s.Attenuation, "initial": s.Initial, "keepAlive": s.KeepAlive,
	}
}

func currentUserEQ() any {
	userEQMu.Lock()
	defer userEQMu.Unlock()
	if !userEQReady {
		return nil
	}
	return userEQ.display()
}

type peakFilter struct{ b0, b1, b2, a1, a2 float64 }

func renderUserCurve(s userEQSettings, rate int) []byte {
	var filters []peakFilter
	user := s.curve()
	for i := range userEQHz {
		gain := 0
		if s.Enabled {
			// The three tone controls are independent offsets above the saved preset.
			zone := 0
			if i >= 3 {
				zone = 1
			}
			if i >= 7 {
				zone = 2
			}
			gain = max(-30, min(30, user[i]+2*s.Tone[zone]))
		}
		if s.RoomEQEnabled && s.RoomCurve[i] != 0 {
			gain = max(-30, min(30, gain+s.RoomCurve[i]))
		}
		if gain == 0 {
			continue
		}
		w := 2 * math.Pi * float64(userEQHz[i]) / float64(rate)
		a := math.Pow(10, float64(gain)/80)
		alpha := math.Sin(w) / (2 * math.Sqrt2) // Q ≈ 1.41 for octave-spaced bands.
		a0 := 1 + alpha/a
		mid := -2 * math.Cos(w) / a0
		filters = append(filters, peakFilter{(1 + alpha*a) / a0, mid, (1 - alpha*a) / a0, mid, (1 - alpha/a) / a0})
	}
	// Reserve headroom for the combined response, including overlapping boosts.
	peak := 1.0
	for hz := 10.0; len(filters) > 0 && hz < float64(rate)/2; hz *= 1.005 {
		z := cmplx.Exp(complex(0, -2*math.Pi*hz/float64(rate)))
		h := complex(1, 0)
		for _, f := range filters {
			h *= (complex(f.b0, 0) + complex(f.b1, 0)*z + complex(f.b2, 0)*z*z) / (1 + complex(f.a1, 0)*z + complex(f.a2, 0)*z*z)
		}
		peak = math.Max(peak, cmplx.Abs(h))
	}
	var data bytes.Buffer
	ceiling := math.Pow(10, -float64(s.Attenuation)/20)
	fmt.Fprintln(&data, rate, len(filters), ceiling/peak)
	for _, f := range filters {
		fmt.Fprintln(&data, f.b0, f.b1, f.b2, f.a1, f.a2)
	}
	if s.Enabled && s.Boost {
		fmt.Fprintln(&data, ceiling)
	}
	return data.Bytes()
}

func stageUserCurve(s userEQSettings) (string, error) {
	rate := 44100
	if model != "CMCC-SL1" {
		rate = 48000
	}
	f, err := os.CreateTemp(filepath.Dir(userEQRuntime), ".cmcc-user-eq-")
	if err != nil {
		return "", err
	}
	if _, err = f.Write(renderUserCurve(s, rate)); err == nil {
		err = f.Chmod(0644)
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}

func loadUserEQ() {
	if !exists(userEQPlugin) {
		return
	}
	if b, err := os.ReadFile(filepath.Join(configDir, userEQFile)); err == nil {
		saved := userEQSettings{Enabled: true, Profile: "factory", RoomEQEnabled: true}
		stored := struct {
			*userEQSettings
			RoomEQEnabled *bool `json:"roomEnabled"`
		}{userEQSettings: &saved}
		if json.Unmarshal(b, &stored) == nil && saved.valid() {
			if stored.RoomEQEnabled == nil {
				saved.RoomEQEnabled = true
			}
			userEQ = saved
		} else {
			log.Print("invalid saved user EQ")
		}
	}
	tmp, err := stageUserCurve(userEQ)
	if err == nil {
		defer os.Remove(tmp)
		err = os.Rename(tmp, userEQRuntime)
	}
	userEQReady = err == nil
	if userEQReady && userEQ.KeepAlive {
		setPlaybackKeepAlive(true)
	}
	if err != nil {
		log.Printf("user EQ unavailable: %v", err)
	}
}

func setUserEQ(name, id string, value *int) (any, error) {
	userEQMu.Lock()
	defer userEQMu.Unlock()
	if !userEQReady {
		return nil, fmt.Errorf("user EQ unavailable")
	}
	next := userEQ
	switch name {
	case "bass", "mid", "treble", "boost", "initial", "attenuation", "keepAlive":
		if value == nil {
			return nil, fmt.Errorf("missing sound value")
		}
		switch name {
		case "initial":
			next.Initial = *value
		case "attenuation":
			next.Attenuation = *value
		case "boost", "keepAlive":
			if *value != 0 && *value != 1 {
				return nil, fmt.Errorf("expected 0 or 1")
			}
			if name == "boost" {
				next.Boost = *value == 1
			} else {
				next.KeepAlive = *value == 1
			}
		default:
			next.Tone[map[string]int{"bass": 0, "mid": 1, "treble": 2}[name]] = *value
		}
	case "reset-tone":
		next.Tone = [3]int{}
		next.Boost = false
	case "profile":
		next.Profile = id
	case "enabled":
		if value == nil || (*value != 0 && *value != 1) {
			return nil, fmt.Errorf("expected 0 or 1")
		}
		next.Enabled = *value == 1
	case "roomEnabled":
		if value == nil || (*value != 0 && *value != 1) {
			return nil, fmt.Errorf("expected 0 or 1")
		}
		next.RoomEQEnabled = *value == 1
	case "band":
		index := -1
		for i, hz := range userEQHz {
			if fmt.Sprint(hz) == id {
				index = i
				break
			}
		}
		if index < 0 || value == nil {
			return nil, fmt.Errorf("invalid EQ band")
		}
		next.Custom = next.curve()
		next.Custom[index] = *value
		next.Profile = "custom"
	case "reset":
		next.Custom = userCurve{}
		next.Profile = "factory"
	default:
		return nil, fmt.Errorf("unknown EQ command")
	}
	if !next.valid() {
		return nil, fmt.Errorf("invalid EQ preset or gain (−15 to +15 dB)")
	}
	if next == userEQ {
		return next.display(), nil
	}
	tmp, err := stageUserCurve(next)
	if err != nil {
		return nil, err
	}
	defer os.Remove(tmp)
	data, _ := json.Marshal(next)
	if err = saveSetting(userEQFile, data); err != nil {
		return nil, err
	}
	if err = os.Rename(tmp, userEQRuntime); err != nil {
		old, _ := json.Marshal(userEQ)
		if restore := saveSetting(userEQFile, old); restore != nil {
			return nil, fmt.Errorf("apply EQ: %v; restore settings: %w", err, restore)
		}
		return nil, err
	}
	if next.KeepAlive != userEQ.KeepAlive {
		setPlaybackKeepAlive(next.KeepAlive)
	}
	userEQ = next
	return next.display(), nil
}

// applyRoomEQCurve updates the independent room-acoustic compensation layer
// without modifying the user's chosen EQ preset, custom bands, or tone sliders.
func applyRoomEQCurve(curve [10]int) error {
	userEQMu.Lock()
	defer userEQMu.Unlock()
	if !userEQReady {
		return nil
	}
	next := userEQ
	next.RoomCurve = userCurve(curve)
	if !next.valid() {
		return fmt.Errorf("invalid room EQ curve")
	}
	if next == userEQ {
		return nil
	}
	tmp, err := stageUserCurve(next)
	if err != nil {
		return err
	}
	defer os.Remove(tmp)
	data, _ := json.Marshal(next)
	if err = saveSetting(userEQFile, data); err != nil {
		return err
	}
	if err = os.Rename(tmp, userEQRuntime); err != nil {
		old, _ := json.Marshal(userEQ)
		_ = saveSetting(userEQFile, old)
		return err
	}
	userEQ = next
	return nil
}
