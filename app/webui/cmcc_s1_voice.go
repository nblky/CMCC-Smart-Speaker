// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"encoding/json"
	"errors"
	"math"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

func s1Integrations() map[string]any {
	wifi, _ := wpa("STATUS")
	address := fields(wifi)["ip_address"]
	listeners, _ := command(2, "netstat", "-lnt")
	var esphome, sendspin bool
	for _, line := range strings.Split(listeners, "\n") {
		columns := strings.Fields(line)
		if len(columns) < 6 || (columns[0] != "tcp" && columns[0] != "tcp6") || columns[5] != "LISTEN" {
			continue
		}
		switch {
		case strings.HasSuffix(columns[3], ":6053"):
			esphome = true
		case strings.HasSuffix(columns[3], ":8928"):
			sendspin = true
		}
	}
	prefs := struct {
		ESPhome  int `json:"esphome_enabled"`
		Sendspin int `json:"sendspin_enabled"`
	}{1, 1}
	if data, err := os.ReadFile("/data/conf/preferences.json"); err == nil {
		_ = json.Unmarshal(data, &prefs)
	}
	return map[string]any{"address": address, "esphome": esphome, "sendspin": sendspin,
		"esphomeEnabled": prefs.ESPhome != 0, "sendspinEnabled": prefs.Sendspin != 0}
}

func setS1Integration(service string, value *int) error {
	if value == nil || (*value != 0 && *value != 1) {
		return errors.New("expected 0 or 1")
	}
	var prefix string
	switch service {
	case "esphome":
		prefix = "CMCC_ESPHOME:"
	case "sendspin":
		prefix = "CMCC_SENDSPIN:"
	default:
		return errors.New("unknown integration")
	}
	return sendS1VoiceControl(prefix + strconv.Itoa(*value))
}

func sendS1VoiceControl(message string) error {
	temp, err := os.MkdirTemp("/run", "cmcc-integration-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(temp)
	conn, err := net.DialUnix("unixgram", &net.UnixAddr{Name: filepath.Join(temp, "reply"), Net: "unixgram"},
		&net.UnixAddr{Name: "/tmp/lva-control.sock", Net: "unixgram"})
	if err != nil {
		return errors.New("voice and music service unavailable")
	}
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
		return err
	}
	if _, err := conn.Write([]byte(message)); err != nil {
		return err
	}
	var reply [16]byte
	n, err := conn.Read(reply[:])
	if err != nil {
		return err
	}
	if string(reply[:n]) != "OK" {
		return errors.New("voice and music service rejected the command")
	}
	return nil
}

func s1VoicePhase() string {
	if model == "MINI-S1" {
		return miniWakePhase()
	}
	phase := read("/run/cmcc-ha-data/voice-state")
	switch phase {
	case "idle", "listening", "thinking", "speaking", "error":
		pid, err := strconv.Atoi(read("/run/cmcc-ha/voice.pid"))
		if err == nil && pid > 0 {
			program, err := os.Readlink("/proc/" + strconv.Itoa(pid) + "/exe")
			if err == nil && program == "/usr/bin/linux-voice-assistant-cpp" {
				return phase
			}
		}
	}
	return "offline"
}

func s1RecentVoiceDirection(now time.Time) *float64 {
	s1Array.Lock()
	defer s1Array.Unlock()
	angle, ok := s1Array.directions.direction(now)
	if !ok {
		return nil
	}
	// Direction estimates start at the top microphone. Report angles from the bottom.
	angle = math.Mod(angle+180, 360)
	return &angle
}

func s1VoiceStatus() map[string]any {
	phase := s1VoicePhase()
	audio, _ := s1Snapshot()
	if (audio.MicMuted || exists("/run/sl1-mic-muted")) && phase != "offline" {
		phase = "muted"
	}
	var direction *float64
	var lights [s1RingLEDs][3]int
	s1Ring.Lock()
	if s1Ring.voicePhase == phase {
		direction = s1Ring.direction
		lights = s1RingLightsByPosition(s1Ring.display)
	}
	s1Ring.Unlock()
	var ringFrame any = lights
	if model == "MINI-S1" {
		ringFrame = speakerRingFrame()
	}
	s1Array.Lock()
	defer s1Array.Unlock()
	ready := validS1Orientation(s1Array.profile.Orientation)
	var axesSaved []bool
	var indicator []int
	if model == "CMCC-SL1" {
		rgb := sl1IndicatorRGB()
		indicator = rgb[:]
		ringFrame = [1][3]int{rgb}
		_, ready = sl1Geometry(s1Array.profile.Axes)
		for _, axis := range s1Array.profile.sl1Bearings() {
			axesSaved = append(axesSaved, len(axis) == 6)
		}
		if phase != "muted" && phase != "offline" {
			if angle, ok := s1Array.directions.direction(time.Now()); ok {
				direction = &angle
			}
		}
	}
	wakeWord, wakeBinary := "和苗和苗", "/opt/cmcc-factory-wake/listen"
	if model == "MINI-S1" {
		wakeWord, wakeBinary = "小度小度", miniWakeRoot+"/listen"
		if ready && phase != "offline" && phase != "muted" {
			if angle, ok := s1Array.directions.direction(time.Now()); ok {
				fromBottom := math.Mod(angle+180, 360)
				direction = &fromBottom
			}
		}
	}
	arrayReady := time.Since(s1Array.last) < time.Second
	var micLevels []float64
	if arrayReady && phase != "muted" && phase != "offline" {
		micLevels = make([]float64, arrayMicCount())
		for channel, power := range s1Array.micPower[:arrayMicCount()] {
			micLevels[channel] = 10 * math.Log10(math.Max(power, 1e-10))
		}
	}
	return map[string]any{
		"phase":            phase,
		"wakeWord":         wakeWord,
		"wakeAvailable":    exists(wakeBinary),
		"echoCancellation": arrayReady && s1Array.referenceReady && phase != "muted" && phase != "offline",
		"arrayReady":       arrayReady,
		"direction":        direction,
		"ringLights":       ringFrame,
		"indicatorRGB":     indicator,
		"microphoneMap":    s1Array.profile.Orientation,
		"microphoneDbfs":   micLevels,
		"orientationReady": ready, "axesSaved": axesSaved,
		"profile": s1Array.profile.Room,
	}
}
