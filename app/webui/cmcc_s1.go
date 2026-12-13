// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const s1RingLEDs = 12

// Zero-based PWM groups, clockwise from the LED immediately to the right of the top microphone.
var s1RingPWMByPosition = [s1RingLEDs]int{3, 2, 1, 0, 11, 10, 9, 8, 7, 6, 5, 4}

var s1Ring struct {
	sync.Mutex
	settings      s1RingSettings
	volume        int
	volumeUntil   time.Time
	bootAt        time.Time
	bootUntil     time.Time
	voicePhase    string
	direction     *float64
	display       [s1RingLEDs][3]int
	initialized   bool
	resetFlashing bool
}

type s1RingSettings struct {
	Enabled    bool   `json:"enabled"`
	Visualizer bool   `json:"visualizer"`
	Style      string `json:"style"`
	Brightness int    `json:"brightness"`
	Volume     bool   `json:"volume"`
	Boot       bool   `json:"boot"`
	Standby    bool   `json:"standby"`
	Idle       [3]int `json:"idle"`
	Balance    [3]int `json:"balance"`
}

var s1DefaultRing = s1RingSettings{
	Enabled: true, Style: "level", Brightness: 100, Volume: true, Boot: true, Standby: true, Balance: [3]int{100, 100, 100}, Idle: [3]int{0, 0, 18},
}
var s1AnalyzeMusic atomic.Bool

func singleZoneSpeakerLights() bool {
	return model == "CMCC-SL1" || model == "MINI-S1"
}

func s1RingPreferences() s1RingSettings {
	s1Ring.Lock()
	defer s1Ring.Unlock()
	return s1Ring.settings
}

func loadS1Ring() {
	defaults := s1DefaultRing
	switch model {
	case "CMCC-SL1":
		defaults.Idle = [3]int{28, 28, 28}
	case "MINI-S1":
		defaults.Idle = [3]int{0, 0, 150}
	}
	s1Ring.settings = defaults
	if data, err := os.ReadFile(filepath.Join(configDir, "ring.json")); err == nil {
		saved := defaults
		if json.Unmarshal(data, &saved) == nil && saved.valid() {
			s1Ring.settings = saved
		}
	}
	s1AnalyzeMusic.Store(s1Ring.settings.Enabled && s1Ring.settings.Visualizer)
	if marker, err := os.OpenFile("/run/cmcc-s1-ring-started", os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600); err == nil {
		marker.Close()
		s1Ring.bootAt = time.Now()
		if singleZoneSpeakerLights() {
			s1Ring.bootUntil = s1Ring.bootAt.Add(2400 * time.Millisecond)
		}
	}
}

func finishS1StartupPrompt() {
	s1Ring.Lock()
	defer s1Ring.Unlock()
	// Give the playback reference and its meter time to drain.
	s1Ring.bootUntil = time.Now().Add(300 * time.Millisecond)
	if minimum := s1Ring.bootAt.Add(1200 * time.Millisecond); s1Ring.bootUntil.Before(minimum) {
		s1Ring.bootUntil = minimum
	}
}

func (s s1RingSettings) valid() bool {
	if s.Brightness < 0 || s.Brightness > 100 || (s.Style != "level" && s.Style != "spectrum") {
		return false
	}
	for _, percent := range s.Balance {
		if percent < 0 || percent > 100 {
			return false
		}
	}
	for _, value := range s.Idle {
		if value < 0 || value > 255 {
			return false
		}
	}
	return true
}

// The caller holds s1Ring. Save first so failed writes leave live settings intact.
func saveS1Ring(next s1RingSettings) error {
	if !next.valid() {
		return errors.New("invalid light ring setting")
	}
	if next == s1Ring.settings {
		return nil
	}
	data, err := json.Marshal(next)
	if err != nil {
		return err
	}
	if err := saveSetting("ring.json", data); err != nil {
		return err
	}
	s1Ring.settings = next
	s1AnalyzeMusic.Store(next.Enabled && next.Visualizer)
	if !next.Volume {
		s1Ring.volumeUntil = time.Time{}
	}
	return nil
}

func setS1RingSetting(name, value string) error {
	s1Ring.Lock()
	defer s1Ring.Unlock()
	next := s1Ring.settings
	switch name {
	case "ring", "visualizer", "volume.ring", "bootanim", "ring.standby":
		if value != "on" && value != "off" {
			return errors.New("expected on or off")
		}
		on := value == "on"
		switch name {
		case "ring":
			next.Enabled = on
		case "visualizer":
			next.Visualizer = on
		case "volume.ring":
			next.Volume = on
		case "bootanim":
			next.Boot = on
		case "ring.standby":
			next.Standby = on
		}
	case "ring.red", "ring.green", "ring.blue":
		if model != "MINI-S1" {
			return errors.New("channel balance unavailable")
		}
		channel := slices.Index([]string{"ring.red", "ring.green", "ring.blue"}, name)
		percent, err := strconv.Atoi(value)
		if err != nil || percent < 0 || percent > 100 {
			return errors.New("channel balance must be 0–100")
		}
		next.Balance[channel] = percent
	case "ring.brightness":
		brightness, err := strconv.Atoi(value)
		if err != nil {
			return errors.New("expected brightness percentage")
		}
		next.Brightness = brightness
	case "visualizer.style":
		next.Style = value
	default:
		return errors.New("unknown light ring setting")
	}
	return saveS1Ring(next)
}

func ringChannel(light, color int) string {
	// Each consecutive triple is wired red, green, blue on the S1 board.
	if singleZoneSpeakerLights() {
		return "/sys/class/leds/" + [...]string{"red", "green", "blue"}[color] + "/brightness"
	}
	return fmt.Sprintf("/sys/class/leds/ring:channel-%02d/brightness", light*3+color+1)
}

func ringColor() []int {
	s1Ring.Lock()
	defer s1Ring.Unlock()
	if _, err := os.Stat(ringChannel(0, 0)); err != nil {
		return nil
	}
	return append([]int(nil), s1Ring.settings.Idle[:]...)
}

func s1RingLights() [s1RingLEDs][3]int {
	s1Ring.Lock()
	defer s1Ring.Unlock()
	return s1RingLightsByPosition(s1Ring.display)
}

func speakerRingFrame() any {
	switch model {
	case "CMCC-SL1":
		return [1][3]int{sl1IndicatorRGB()}
	case "MINI-S1":
		s1Ring.Lock()
		defer s1Ring.Unlock()
		return [1][3]int{s1Ring.display[0]}
	default:
		return s1RingLights()
	}
}

func s1RingLightsByPosition(pwmFrame [s1RingLEDs][3]int) (frame [s1RingLEDs][3]int) {
	for position, group := range s1RingPWMByPosition {
		frame[position] = pwmFrame[group]
	}
	return frame
}

func setRingColor(rgb []int) error {
	if len(rgb) != 3 {
		return errors.New("RGB required")
	}
	s1Ring.Lock()
	defer s1Ring.Unlock()
	next := s1Ring.settings
	next.Idle = [3]int(rgb)
	return saveS1Ring(next)
}

func s1VolumeLights(count int) [s1RingLEDs][3]int {
	const firstLight = 10 // LED 11 in hardware channel order.
	var lights [s1RingLEDs][3]int
	for position := 0; position < count; position++ {
		lights[(firstLight+position)%len(lights)] = [3]int{64, 24, 0}
	}
	return lights
}

func writeS1Lights(lights [s1RingLEDs][3]int) error {
	var err error
	count := len(lights)
	if singleZoneSpeakerLights() {
		count = 1
	}
	for light, colorValues := range lights[:count] {
		for color, value := range colorValues {
			if s1Ring.initialized && value == s1Ring.display[light][color] {
				continue
			}
			if writeErr := os.WriteFile(ringChannel(light, color), []byte(strconv.Itoa(value)), 0); writeErr != nil {
				err = errors.Join(err, writeErr)
			} else {
				s1Ring.display[light][color] = value
			}
		}
	}
	if err == nil {
		s1Ring.initialized = true
	}
	return err
}

func s1VoiceLights(rgb [3]int, direction *float64) [s1RingLEDs][3]int {
	var lights [s1RingLEDs][3]int
	for i := range lights {
		strength := 1.0
		if direction != nil {
			// From the top, LED centres are 15°, 45° and so on. The API starts at the bottom.
			ledAngle := 15 + float64(i)*30
			distance := math.Abs(math.Remainder(ledAngle-(*direction+180), 360))
			strength = min(1, max(0, (30-distance)/15))
		}
		for channel, value := range rgb {
			lights[i][channel] = int(math.Round(float64(value) * strength))
		}
	}
	return lights
}

func s1RingLightsByPWM(frame [s1RingLEDs][3]int) (pwmFrame [s1RingLEDs][3]int) {
	for position, group := range s1RingPWMByPosition {
		pwmFrame[group] = frame[position]
	}
	return pwmFrame
}

func showS1VolumeRing(step int) {
	s1Ring.Lock()
	defer s1Ring.Unlock()
	if s1Ring.voicePhase != "" || !s1Ring.settings.Volume {
		return
	}
	s1Ring.volume = step
	s1Ring.volumeUntil = time.Now().Add(2 * time.Second)
}

// The SL1 panel publishes the effective master percentage for every receiver
// and the keys. Its twelve key positions use the factory gain percentages.
func sl1LightStep(percent int) int {
	if percent == 0 {
		return 0
	}
	best := 0
	for i, level := range s1GainSteps {
		if math.Abs(float64(level-percent)) < math.Abs(float64(s1GainSteps[best]-percent)) {
			best = i
		}
	}
	return best + 1
}

func flashMiniFactoryReset() {
	const interval = 100 * time.Millisecond
	var dark, red [s1RingLEDs][3]int
	red[0] = [3]int{255, 0, 0}

	s1Ring.Lock()
	s1Ring.resetFlashing = true
	s1Ring.Unlock()

	// Start with a dark interval so four pulses are visible even when
	// standby was already set to red. Use the hardware brightness.
	frames := [9][s1RingLEDs][3]int{dark, red, dark, red, dark, red, dark, red, dark}
	for _, frame := range frames {
		s1Ring.Lock()
		err := writeS1Lights(frame)
		s1Ring.Unlock()
		if err != nil {
			log.Printf("MINI-S1 factory reset light: %v", err)
		}
		time.Sleep(interval)
	}
}

func followSpeakerLights() {
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	bootRGB, muteRGB := [3]int{0, 0, 32}, [3]int{48, 0, 0}
	listenRGB, thinkRGB, speakRGB := [3]int{0, 52, 64}, [3]int{26, 0, 52}, [3]int{0, 30, 64}
	if model == "MINI-S1" {
		// Boot, mute and speech use the factory palette. Green marks a local wake.
		bootRGB, muteRGB = [3]int{150, 150, 150}, [3]int{255, 0, 153}
		listenRGB = [3]int{0, 200, 0}
		thinkRGB, speakRGB = [3]int{51, 153, 204}, [3]int{51, 153, 204}
	}
	var lastError time.Time
	lastPercent := -1
	for now := range ticker.C {
		phase := s1VoicePhase()
		audio, _ := s1Snapshot()
		if model == "CMCC-SL1" {
			value, _, _ := strings.Cut(read("/run/sl1-speaker.state"), " ")
			if percent, err := strconv.Atoi(value); err == nil {
				if lastPercent >= 0 && percent != lastPercent {
					showS1VolumeRing(sl1LightStep(percent))
				}
				lastPercent = percent
			}
			audio.MediaMuted = lastPercent == 0
			audio.MicMuted = exists("/run/sl1-mic-muted")
		}
		if audio.MicMuted {
			phase = ""
		}
		var direction *float64
		if phase == "listening" && !singleZoneSpeakerLights() {
			direction = s1RecentVoiceDirection(now)
		}
		var rgb [3]int
		switch phase {
		case "listening":
			rgb = listenRGB
		case "thinking":
			rgb = thinkRGB
		case "speaking":
			rgb = speakRGB
			if sharedVoiceBoard() && exists("/run/cmcc-ha/quiet") {
				rgb = [3]int{0, 5, 10}
			}
		default:
			phase = ""
		}
		s1Ring.Lock()
		if s1Ring.resetFlashing {
			s1Ring.Unlock()
			continue
		}
		phaseChanged := phase != s1Ring.voicePhase
		if phase == "" || (phaseChanged && phase == "listening") {
			s1Ring.direction = nil
		}
		directionFound := phase == "listening" && s1Ring.direction == nil && direction != nil
		if directionFound {
			s1Ring.direction = direction
		}
		if phaseChanged && phase != "" {
			s1Ring.volumeUntil = time.Time{}
		}
		s1Ring.voicePhase = phase
		prefs := s1Ring.settings
		playing := s1ReceiverPlaying.Load() || now.UnixNano() < s1HAMediaUntil.Load()
		var lights [s1RingLEDs][3]int
		switch {
		case !prefs.Enabled:
		case !s1Ring.bootAt.IsZero() && (s1Ring.bootUntil.IsZero() || now.Before(s1Ring.bootUntil)):
			if prefs.Boot && singleZoneSpeakerLights() {
				if now.Sub(s1Ring.bootAt)/(400*time.Millisecond)%2 == 0 {
					lights[0] = bootRGB
				}
			} else if prefs.Boot {
				var frame [s1RingLEDs][3]int
				position := int(now.Sub(s1Ring.bootAt)/(60*time.Millisecond)) % s1RingLEDs
				frame[position] = [3]int{0, 24, 64}
				frame[(position+s1RingLEDs-1)%s1RingLEDs] = [3]int{0, 8, 22}
				lights = s1RingLightsByPWM(frame)
			} else if prefs.Standby && !playing {
				lights = s1VoiceLights(prefs.Idle, nil)
			}
		case phase != "":
			lights = s1RingLightsByPWM(s1VoiceLights(rgb, s1Ring.direction))
		case now.Before(s1Ring.volumeUntil):
			if model == "MINI-S1" {
				// Keep the common orange hue, using the full single-zone PWM range.
				step := s1Ring.volume
				lights[0] = [3]int{(255*step + 6) / 12, (96*step + 6) / 12, 0}
			} else if singleZoneSpeakerLights() {
				lights[0] = [3]int{8 * s1Ring.volume, 3 * s1Ring.volume, 0}
			} else {
				lights = s1VolumeLights(s1Ring.volume)
			}
		case audio.MicMuted:
			lights = s1VoiceLights(muteRGB, nil)
		case !playing && sharedVoiceBoard() && exists("/run/cmcc-ha/night"):
			lights = s1VoiceLights([3]int{32, 12, 3}, nil)
		default:
			lights = s1IdleOrMusicLights(now, prefs, playing, audio.MediaMuted)
		}
		for i := range lights {
			for channel, value := range lights[i] {
				if model == "MINI-S1" {
					lights[i][channel] = (value*prefs.Brightness*prefs.Balance[channel] + 5000) / 10000
				} else {
					lights[i][channel] = (value*prefs.Brightness + 50) / 100
				}
			}
		}
		if err := writeS1Lights(lights); err != nil && now.Sub(lastError) > 5*time.Second {
			log.Printf("S1 light ring: %v", err)
			lastError = now
		}
		s1Ring.Unlock()
	}
}

func toggleReceiverPlayback() {
	local := currentMusic()
	if local.State == "playing" || local.State == "loading" {
		_ = controlMusic("pause", 0)
		return
	}
	states := mediaStatus()
	for _, status := range []struct{ state, action string }{{"playing", "Pause"}, {"paused", "Play"}} {
		if status.state == "paused" && local.State == "paused" {
			_ = controlMusic("resume", 0)
			return
		}
		for _, name := range []string{"airplay", "dlna", "bluetooth"} {
			if states[name].State == status.state {
				if err := remotePlayback(name, status.action); err != nil {
					log.Printf("S1 play/pause: %v", err)
				}
				return
			}
		}
	}
}
