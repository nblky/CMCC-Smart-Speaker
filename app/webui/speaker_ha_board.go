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

const cmccWakeChimeDisabled = "/run/cmcc-ha-wake-chime-off"
const cmccHABoardSocket = "/run/cmcc-ha-board.sock"

var cmccHAMediaUntil atomic.Int64

type cmccSoundSettings struct {
	Operation bool `json:"operation"`
	Startup   bool `json:"startup"`
	Wake      bool `json:"wake"`
}

var cmccDefaultSounds = cmccSoundSettings{Operation: true, Startup: true, Wake: true}

var cmccSounds = struct {
	sync.Mutex
	settings cmccSoundSettings
}{settings: cmccDefaultSounds}

func cmccSoundPreferences() cmccSoundSettings {
	cmccSounds.Lock()
	defer cmccSounds.Unlock()
	return cmccSounds.settings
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

func applySoundMarkers(settings cmccSoundSettings) error {
	if model == "CMCC-SL1" {
		if err := setSoundMarker("/run/cmcc-operation-sounds-off", settings.Operation); err != nil {
			return err
		}
		if err := setSoundMarker("/run/cmcc-startup-chime-off", settings.Startup); err != nil {
			return err
		}
	}
	return setSoundMarker(cmccWakeChimeDisabled, settings.Wake)
}

func loadCMCCSoundSettings() {
	if data, err := os.ReadFile(configDir + "/sounds.json"); err == nil {
		if saved, err := decodeCMCCSoundSettings(data); err == nil {
			cmccSounds.settings = saved
		}
	}
	if err := applySoundMarkers(cmccSounds.settings); err != nil {
		log.Printf("sound settings: %v", err)
	}
}

func decodeCMCCSoundSettings(data []byte) (cmccSoundSettings, error) {
	saved := cmccDefaultSounds
	stored := struct {
		*cmccSoundSettings
		Startup *bool `json:"startup"`
	}{cmccSoundSettings: &saved}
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

func setCMCCSound(name string, enabled bool) error {
	cmccSounds.Lock()
	defer cmccSounds.Unlock()
	next := cmccSounds.settings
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
		return errors.Join(err, applySoundMarkers(cmccSounds.settings))
	}
	data, err := json.Marshal(next)
	if err == nil {
		err = saveSetting("sounds.json", data)
	}
	if err != nil {
		return errors.Join(err, applySoundMarkers(cmccSounds.settings))
	}
	cmccSounds.settings = next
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

func publishCMCCHABoard() {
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
		ring := cmccRingPreferences()
		sounds := cmccSoundPreferences()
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

func listenCMCCHABoard() {
	_ = os.Remove(cmccHABoardSocket)
	conn, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: cmccHABoardSocket, Net: "unixgram"})
	if err != nil {
		log.Printf("CMCC ESPHome controls: %v", err)
		return
	}
	defer conn.Close()
	if err := os.Chmod(cmccHABoardSocket, 0600); err != nil {
		log.Printf("CMCC ESPHome controls: %v", err)
		return
	}
	var buf [128]byte
	for {
		n, err := conn.Read(buf[:])
		if err != nil {
			return
		}
		name, value, _ := strings.Cut(string(buf[:n]), "=")
		if err := cmccHABoardCommand(name, value); err != nil {
			log.Printf("CMCC ESPHome control %q: %v", name, err)
		}
	}
}

func cmccHABoardCommand(name, value string) error {
	if !sharedVoiceBoard() && (name == "ring_brightness" || name == "speaker_ring" || name == "music_lights") {
		return errors.New("ring control unavailable")
	}
	switch name {
	case "bluetooth_pair":
		return openPairWindow()
	case "ring_brightness":
		return setCMCCRingSetting("ring.brightness", value)
	}
	if value != "on" && value != "off" {
		return errors.New("expected on or off")
	}
	switch name {
	case "speaker_ring":
		return setCMCCRingSetting("ring", value)
	case "music_lights":
		return setCMCCRingSetting("visualizer", value)
	case "speaker_bluetooth":
		return setBluetoothPower(value == "on")
	case "media_playing":
		var deadline int64
		if value == "on" {
			deadline = time.Now().Add(2500 * time.Millisecond).UnixNano()
		}
		cmccHAMediaUntil.Store(deadline)
		return nil
	case "operation_sounds", "startup_chime", "wake_chime":
		return setCMCCSound(name, value == "on")
	default:
		return errors.New("unknown board control")
	}
}
