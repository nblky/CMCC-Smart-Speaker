// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"encoding/json"
	"errors"
	"log"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const s1WakeChimeDisabled = "/run/cmcc-ha-wake-chime-off"
const s1HABoardSocket = "/run/cmcc-ha-board.sock"

var s1HAMediaUntil atomic.Int64

type s1SoundSettings struct {
	Operation bool `json:"operation"`
	Startup   bool `json:"startup"`
	Wake      bool `json:"wake"`
}

var s1DefaultSounds = s1SoundSettings{Operation: true, Startup: true, Wake: true}

var s1Sounds = struct {
	sync.Mutex
	settings s1SoundSettings
}{settings: s1DefaultSounds}

func s1SoundPreferences() s1SoundSettings {
	s1Sounds.Lock()
	defer s1Sounds.Unlock()
	return s1Sounds.settings
}

func setSoundMarker(path string, enabled bool) error {
	if enabled {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	return os.WriteFile(path, nil, 0600)
}

func applySoundMarkers(settings s1SoundSettings) error {
	if model == "CMCC-SL1" {
		if err := setSoundMarker("/run/cmcc-operation-sounds-off", settings.Operation); err != nil {
			return err
		}
		if err := setSoundMarker("/run/cmcc-startup-chime-off", settings.Startup); err != nil {
			return err
		}
	}
	return setSoundMarker(s1WakeChimeDisabled, settings.Wake)
}

func loadS1SoundSettings() {
	if data, err := os.ReadFile(configDir + "/sounds.json"); err == nil {
		if saved, err := decodeS1SoundSettings(data); err == nil {
			s1Sounds.settings = saved
		}
	}
	if err := applySoundMarkers(s1Sounds.settings); err != nil {
		log.Printf("sound settings: %v", err)
	}
}

func decodeS1SoundSettings(data []byte) (s1SoundSettings, error) {
	saved := s1DefaultSounds
	stored := struct {
		*s1SoundSettings
		Startup *bool `json:"startup"`
	}{s1SoundSettings: &saved}
	if err := json.Unmarshal(data, &stored); err != nil {
		return saved, err
	}
	// The previous release controlled startup with the operation-sounds switch.
	saved.Startup = saved.Operation
	if stored.Startup != nil {
		saved.Startup = *stored.Startup
	}
	return saved, nil
}

func setS1Sound(name string, enabled bool) error {
	s1Sounds.Lock()
	defer s1Sounds.Unlock()
	next := s1Sounds.settings
	switch name {
	case "wake_chime":
		next.Wake = enabled
	case "startup_chime":
		next.Startup = enabled
	case "operation_sounds":
		next.Operation = enabled
	default:
		return errors.New("unknown sound setting")
	}
	if err := applySoundMarkers(next); err != nil {
		return errors.Join(err, applySoundMarkers(s1Sounds.settings))
	}
	data, err := json.Marshal(next)
	if err == nil {
		err = saveSetting("sounds.json", data)
	}
	if err != nil {
		return errors.Join(err, applySoundMarkers(s1Sounds.settings))
	}
	s1Sounds.settings = next
	return nil
}

type wifiSignalSampler struct {
	rssi atomic.Int32 // Zero means unavailable; valid dBm values are negative.
}

func (s *wifiSignalSampler) poll(query func(string) (string, error)) time.Duration {
	data, err := query("SIGNAL_POLL")
	value, parseErr := strconv.Atoi(fields(data)["RSSI"])
	if err != nil || parseErr != nil || value < -127 || value >= 0 {
		value = 0
	}
	s.rssi.Store(int32(value))
	if value < -65 {
		return 5 * time.Second
	}
	return time.Minute
}

func (s *wifiSignalSampler) addTo(state map[string]any) {
	if value := s.rssi.Load(); value != 0 {
		state["wifi_signal"] = int(value)
	}
}

func publishS1HABoard() {
	// Prime the first snapshot, then sample independently of the board loop.
	var signal wifiSignalSampler
	go func(delay time.Duration) {
		for {
			time.Sleep(delay)
			delay = signal.poll(wpa)
		}
	}(signal.poll(wpa))

	for {
		stats := telemetry()
		ring := s1RingPreferences()
		sounds := s1SoundPreferences()
		state := map[string]any{
			"operation_sounds": sounds.Operation, "startup_chime": sounds.Startup, "wake_chime": sounds.Wake,
			"speaker_ring": ring.Enabled, "ring_brightness": ring.Brightness,
			"music_lights": ring.Visualizer,
		}
		for _, temp := range stats["temps"].([]map[string]any) {
			name, _ := temp["name"].(string)
			if name == "aml_thermal" || strings.Contains(strings.ToLower(name), "cpu") {
				state["cpu_temperature"] = temp["c"]
				break
			}
		}
		mem := stats["mem"].(map[string]any)
		total, available := mem["total_kb"].(int64), mem["available_kb"].(int64)
		if total > 0 && available >= 0 && available <= total {
			state["memory_usage"] = float64(total-available) * 100 / float64(total)
			state["memory_available"] = float64(available) / 1024
		}
		signal.addTo(state)
		if data, err := command(2, "hciconfig", "hci0"); err == nil {
			state["speaker_bluetooth"] = strings.Contains(data, "UP RUNNING")
		}
		data, _ := json.Marshal(state)
		const status = "/run/cmcc-ha-board.json"
		if err := os.WriteFile(status+".new", data, 0600); err == nil {
			_ = os.Rename(status+".new", status)
		}
		time.Sleep(2 * time.Second)
	}
}

func listenS1HABoard() {
	_ = os.Remove(s1HABoardSocket)
	conn, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: s1HABoardSocket, Net: "unixgram"})
	if err != nil {
		log.Printf("S1 ESPHome controls: %v", err)
		return
	}
	defer conn.Close()
	if err := os.Chmod(s1HABoardSocket, 0600); err != nil {
		log.Printf("S1 ESPHome controls: %v", err)
		return
	}
	var buf [128]byte
	for {
		n, err := conn.Read(buf[:])
		if err != nil {
			return
		}
		name, value, _ := strings.Cut(string(buf[:n]), "=")
		if err := s1HABoardCommand(name, value); err != nil {
			log.Printf("S1 ESPHome control %q: %v", name, err)
		}
	}
}

func s1HABoardCommand(name, value string) error {
	if !sharedVoiceBoard() && (name == "ring_brightness" || name == "speaker_ring" || name == "music_lights") {
		return errors.New("ring control unavailable")
	}
	switch name {
	case "bluetooth_pair":
		return openPairWindow()
	case "ring_brightness":
		return setS1RingSetting("ring.brightness", value)
	}
	if value != "on" && value != "off" {
		return errors.New("expected on or off")
	}
	switch name {
	case "speaker_ring":
		return setS1RingSetting("ring", value)
	case "music_lights":
		return setS1RingSetting("visualizer", value)
	case "speaker_bluetooth":
		return setBluetoothPower(value == "on")
	case "media_playing":
		var deadline int64
		if value == "on" {
			deadline = time.Now().Add(2500 * time.Millisecond).UnixNano()
		}
		s1HAMediaUntil.Store(deadline)
		return nil
	case "operation_sounds", "startup_chime", "wake_chime":
		return setS1Sound(name, value == "on")
	default:
		return errors.New("unknown board control")
	}
}
