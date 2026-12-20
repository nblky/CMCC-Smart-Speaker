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

const cmccRingLEDs = 12

// Zero-based PWM groups, clockwise from the LED immediately to the right of the top microphone.
var s1RingPWMByPosition = [cmccRingLEDs]int{3, 2, 1, 0, 11, 10, 9, 8, 7, 6, 5, 4}

var cmccRing struct {
	sync.Mutex
	settings      cmccRingSettings
	volume        int
	volumeUntil   time.Time
	bootAt        time.Time
	bootUntil     time.Time
	voicePhase    string
	direction     *float64
	confidence    float64
	lastWake      *s1WakeBearing
	fading        bool
	display       [cmccRingLEDs][3]int
	initialized   bool
	resetFlashing bool
}

type cmccRingSettings struct {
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

var cmccDefaultRing = cmccRingSettings{
	Enabled: true, Style: "level", Brightness: 100, Volume: true, Boot: true, Standby: true, Balance: [3]int{100, 100, 100}, Idle: [3]int{0, 0, 18},
}
var cmccAnalyzeMusic atomic.Bool

func singleZoneSpeakerLights() bool {
	return model == "CMCC-SL1" || model == miniModel
}

func cmccRingPreferences() cmccRingSettings {
	cmccRing.Lock()
	defer cmccRing.Unlock()
	return cmccRing.settings
}

func loadCMCCRing() {
	defaults := cmccDefaultRing
	switch model {
	case "CMCC-SL1":
		defaults.Idle = [3]int{28, 28, 28}
	case miniModel:
		defaults.Idle = [3]int{0, 0, 150}
	}
	cmccRing.settings = defaults
	if data, err := os.ReadFile(filepath.Join(configDir, "ring.json")); err == nil {
		saved := defaults
		if json.Unmarshal(data, &saved) == nil && saved.valid() {
			cmccRing.settings = saved
		}
	}
	cmccAnalyzeMusic.Store(cmccRing.settings.Enabled && cmccRing.settings.Visualizer)
	if marker, err := os.OpenFile("/run/cmcc-ring-started", os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600); err == nil {
		marker.Close()
		cmccRing.bootAt = time.Now()
		if singleZoneSpeakerLights() {
			cmccRing.bootUntil = cmccRing.bootAt.Add(2400 * time.Millisecond)
		}
	}
}

func finishCMCCStartupPrompt() {
	cmccRing.Lock()
	defer cmccRing.Unlock()
	// Give the playback reference and its meter time to drain.
	cmccRing.bootUntil = time.Now().Add(300 * time.Millisecond)
	if minimum := cmccRing.bootAt.Add(1200 * time.Millisecond); cmccRing.bootUntil.Before(minimum) {
		cmccRing.bootUntil = minimum
	}
}

func (s cmccRingSettings) valid() bool {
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

// The caller holds cmccRing. Save first so failed writes leave live settings intact.
func saveCMCCRing(next cmccRingSettings) error {
	if !next.valid() {
		return errors.New("invalid light ring setting")
	}
	if next == cmccRing.settings {
		return nil
	}
	data, err := json.Marshal(next)
	if err != nil {
		return err
	}
	if err := saveSetting("ring.json", data); err != nil {
		return err
	}
	cmccRing.settings = next
	cmccAnalyzeMusic.Store(next.Enabled && next.Visualizer)
	if !next.Volume {
		cmccRing.volumeUntil = time.Time{}
	}
	return nil
}

func setCMCCRingSetting(name, value string) error {
	cmccRing.Lock()
	defer cmccRing.Unlock()
	next := cmccRing.settings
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
		if model != miniModel {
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
	return saveCMCCRing(next)
}

func ringChannel(light, color int) string {
	// Each consecutive triple is wired red, green, blue on the S1 board.
	if singleZoneSpeakerLights() {
		return "/sys/class/leds/" + [...]string{"red", "green", "blue"}[color] + "/brightness"
	}
	return fmt.Sprintf("/sys/class/leds/ring:channel-%02d/brightness", light*3+color+1)
}

func ringColor() []int {
	cmccRing.Lock()
	defer cmccRing.Unlock()
	if _, err := os.Stat(ringChannel(0, 0)); err != nil {
		return nil
	}
	return append([]int(nil), cmccRing.settings.Idle[:]...)
}

func cmccRingLights() [cmccRingLEDs][3]int {
	cmccRing.Lock()
	defer cmccRing.Unlock()
	return s1RingLightsByPosition(cmccRing.display)
}

func speakerRingFrame() any {
	switch model {
	case "CMCC-SL1":
		return [1][3]int{sl1IndicatorRGB()}
	case miniModel:
		cmccRing.Lock()
		defer cmccRing.Unlock()
		return [1][3]int{cmccRing.display[0]}
	default:
		return cmccRingLights()
	}
}

func s1RingLightsByPosition(pwmFrame [cmccRingLEDs][3]int) (frame [cmccRingLEDs][3]int) {
	for position, group := range s1RingPWMByPosition {
		frame[position] = pwmFrame[group]
	}
	return frame
}

func setRingColor(rgb []int) error {
	if len(rgb) != 3 {
		return errors.New("RGB required")
	}
	cmccRing.Lock()
	defer cmccRing.Unlock()
	next := cmccRing.settings
	next.Idle = [3]int(rgb)
	return saveCMCCRing(next)
}

func cmccVolumeLights(count int) [cmccRingLEDs][3]int {
	const firstLight = 10 // LED 11 in hardware channel order.
	var lights [cmccRingLEDs][3]int
	for position := 0; position < count; position++ {
		lights[(firstLight+position)%len(lights)] = [3]int{64, 24, 0}
	}
	return lights
}

func writeS1Lights(lights [cmccRingLEDs][3]int) error {
	var err error
	count := len(lights)
	if singleZoneSpeakerLights() {
		count = 1
	}
	for light, colorValues := range lights[:count] {
		for color, value := range colorValues {
			if cmccRing.initialized && value == cmccRing.display[light][color] {
				continue
			}
			if writeErr := os.WriteFile(ringChannel(light, color), []byte(strconv.Itoa(value)), 0); writeErr != nil {
				err = errors.Join(err, writeErr)
			} else {
				cmccRing.display[light][color] = value
			}
		}
	}
	if err == nil {
		cmccRing.initialized = true
	}
	return err
}

func cmccVoiceLights(rgb [3]int, direction *float64) [cmccRingLEDs][3]int {
	var lights [cmccRingLEDs][3]int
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

// The four axis microphones sit between LEDs, 15 degrees from each neighbour.
// Interpolate a symmetric pair of cores and two dim shoulders. The outer
// weight reaches zero before it can jump across the 0/360 degree boundary.
func s1VoiceLights(rgb [3]int, direction *float64) [cmccRingLEDs][3]int {
	if direction == nil {
		return [cmccRingLEDs][3]int{0: rgb, 4: rgb, 8: rgb}
	}
	var lights [cmccRingLEDs][3]int
	for i := range lights {
		d := math.Abs(math.Remainder(15+30*float64(i)-(*direction+180), 360))
		if d >= 60 {
			continue
		}
		weight := math.Exp2(-max(0, d-15)/15) * min(1, (60-d)/15)
		for c, v := range rgb {
			lights[i][c] = int(math.Round(float64(v) * weight))
		}
	}
	return lights
}

type s1WakeBearing struct {
	Angle      *float64 `json:"angle"`
	Confidence float64  `json:"confidence"`
	At         int64    `json:"at"`
}

const s1FadeDuration = 800 * time.Millisecond

type s1VoiceTail struct {
	frame [cmccRingLEDs][3]int
	until time.Time
}

func (t *s1VoiceTail) fade(now time.Time) (frame [cmccRingLEDs][3]int, active bool) {
	remaining := t.until.Sub(now)
	if remaining <= 0 {
		return frame, false
	}
	f := min(1, float64(remaining)/float64(s1FadeDuration))
	f = f * f * (3 - 2*f)
	for i, rgb := range t.frame {
		for c, v := range rgb {
			frame[i][c] = int(math.Round(float64(v) * f))
		}
	}
	return frame, true
}

func s1RingLightsByPWM(frame [cmccRingLEDs][3]int) (pwmFrame [cmccRingLEDs][3]int) {
	for position, group := range s1RingPWMByPosition {
		pwmFrame[group] = frame[position]
	}
	return pwmFrame
}

func showCMCCVolumeRing(step int) {
	cmccRing.Lock()
	defer cmccRing.Unlock()
	if cmccRing.voicePhase != "" || !cmccRing.settings.Volume {
		return
	}
	cmccRing.volume = step
	cmccRing.volumeUntil = time.Now().Add(2 * time.Second)
}

// The SL1 panel publishes the effective master percentage for every receiver
// and the keys. Its twelve key positions use the factory gain percentages.
func sl1LightStep(percent int) int {
	if percent == 0 {
		return 0
	}
	best := 0
	for i, level := range cmccGainSteps {
		if math.Abs(float64(level-percent)) < math.Abs(float64(cmccGainSteps[best]-percent)) {
			best = i
		}
	}
	return best + 1
}

func flashMiniFactoryReset() {
	const interval = 100 * time.Millisecond
	var dark, red [cmccRingLEDs][3]int
	red[0] = [3]int{255, 0, 0}

	cmccRing.Lock()
	cmccRing.resetFlashing = true
	cmccRing.Unlock()

	// Start with a dark interval so four pulses are visible even when
	// standby was already set to red. Use the hardware brightness.
	frames := [9][cmccRingLEDs][3]int{dark, red, dark, red, dark, red, dark, red, dark}
	for _, frame := range frames {
		cmccRing.Lock()
		err := writeS1Lights(frame)
		cmccRing.Unlock()
		if err != nil {
			log.Printf("MINI S1I factory reset light: %v", err)
		}
		time.Sleep(interval)
	}
}

func followSpeakerLights() {
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	bootRGB, muteRGB := [3]int{0, 0, 32}, [3]int{48, 0, 0}
	listenRGB, thinkRGB, speakRGB := [3]int{0, 52, 64}, [3]int{26, 0, 52}, [3]int{0, 30, 64}
	if model == miniModel {
		// Boot, mute and speech use the factory palette. Green marks a local wake.
		bootRGB, muteRGB = [3]int{150, 150, 150}, [3]int{255, 0, 153}
		listenRGB = [3]int{0, 200, 0}
		thinkRGB, speakRGB = [3]int{51, 153, 204}, [3]int{51, 153, 204}
	}
	var lastError time.Time
	var lastVoicePhase string
	var tail s1VoiceTail
	lastPercent := -1
	for now := range ticker.C {
		phase := cmccVoicePhase()
		if model == "CMCC-S1" && phase != lastVoicePhase {
			// cmccVoicePhase returns only known states, including offline.
			s1RecordVoice(phase)
			lastVoicePhase = phase
		}
		audio, _ := cmccSnapshot()
		if model == "CMCC-SL1" {
			value, _, _ := strings.Cut(read("/run/cmcc-speaker.state"), " ")
			if percent, err := strconv.Atoi(value); err == nil {
				if lastPercent >= 0 && percent != lastPercent {
					showCMCCVolumeRing(sl1LightStep(percent))
				}
				lastPercent = percent
			}
			audio.MediaMuted = lastPercent == 0
			audio.MicMuted = exists("/run/cmcc-mic-muted")
		}
		if audio.MicMuted {
			phase = ""
		}
		var direction *float64
		var confidence float64
		if phase == "listening" && !singleZoneSpeakerLights() {
			direction, confidence = cmccRecentVoiceDirection(now)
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
		cmccRing.Lock()
		if cmccRing.resetFlashing {
			cmccRing.Unlock()
			continue
		}
		phaseChanged := phase != cmccRing.voicePhase
		cmccRing.fading = false
		if model == "CMCC-S1" {
			if !cmccRing.settings.Enabled || audio.MicMuted || now.Before(cmccRing.volumeUntil) {
				tail = s1VoiceTail{}
			} else if phaseChanged && phase == "" && cmccRing.voicePhase != "" && lastVoicePhase == "idle" {
				tail.until = now.Add(s1FadeDuration)
			} else if phase != "" || lastVoicePhase != "idle" {
				tail.until = time.Time{}
			}
			if phaseChanged && phase == "listening" {
				cmccRing.lastWake = &s1WakeBearing{At: now.Unix()}
			}
		}
		if phase == "" || (phaseChanged && phase == "listening") {
			cmccRing.direction = nil
			cmccRing.confidence = 0
		}
		directionFound := phase == "listening" && cmccRing.direction == nil && direction != nil
		if directionFound {
			cmccRing.direction = direction
			cmccRing.confidence = confidence
			if model == "CMCC-S1" {
				cmccRing.lastWake = &s1WakeBearing{Angle: direction, Confidence: confidence, At: now.Unix()}
			}
		}
		if phaseChanged && phase != "" {
			cmccRing.volumeUntil = time.Time{}
		}
		cmccRing.voicePhase = phase
		prefs := cmccRing.settings
		playing := cmccReceiverPlaying.Load() || now.UnixNano() < cmccHAMediaUntil.Load()
		var lights [cmccRingLEDs][3]int
		switch {
		case !prefs.Enabled:
		case !cmccRing.bootAt.IsZero() && (cmccRing.bootUntil.IsZero() || now.Before(cmccRing.bootUntil)):
			if prefs.Boot && singleZoneSpeakerLights() {
				if now.Sub(cmccRing.bootAt)/(400*time.Millisecond)%2 == 0 {
					lights[0] = bootRGB
				}
			} else if prefs.Boot {
				var frame [cmccRingLEDs][3]int
				position := int(now.Sub(cmccRing.bootAt)/(60*time.Millisecond)) % cmccRingLEDs
				frame[position] = [3]int{0, 24, 64}
				frame[(position+cmccRingLEDs-1)%cmccRingLEDs] = [3]int{0, 8, 22}
				lights = s1RingLightsByPWM(frame)
			} else if prefs.Standby && !playing {
				lights = cmccVoiceLights(prefs.Idle, nil)
			}
		case phase != "":
			if model == "CMCC-S1" {
				lights = s1RingLightsByPWM(s1VoiceLights(rgb, cmccRing.direction))
				tail.frame = lights
			} else {
				lights = s1RingLightsByPWM(cmccVoiceLights(rgb, cmccRing.direction))
			}
		case now.Before(cmccRing.volumeUntil):
			if model == miniModel {
				// Keep the common orange hue, using the full single-zone PWM range.
				step := cmccRing.volume
				lights[0] = [3]int{(255*step + 6) / 12, (96*step + 6) / 12, 0}
			} else if singleZoneSpeakerLights() {
				lights[0] = [3]int{8 * cmccRing.volume, 3 * cmccRing.volume, 0}
			} else {
				lights = cmccVolumeLights(cmccRing.volume)
			}
		case audio.MicMuted:
			lights = cmccVoiceLights(muteRGB, nil)
		case model == "CMCC-S1" && now.Before(tail.until):
			lights, cmccRing.fading = tail.fade(now)
		case !playing && sharedVoiceBoard() && exists("/run/cmcc-ha/night"):
			lights = cmccVoiceLights([3]int{32, 12, 3}, nil)
		default:
			lights = cmccIdleOrMusicLights(now, prefs, playing, audio.MediaMuted)
		}
		for i := range lights {
			for channel, value := range lights[i] {
				if model == miniModel {
					lights[i][channel] = (value*prefs.Brightness*prefs.Balance[channel] + 5000) / 10000
				} else {
					lights[i][channel] = (value*prefs.Brightness + 50) / 100
				}
			}
		}
		if err := writeS1Lights(lights); err != nil && now.Sub(lastError) > 5*time.Second {
			log.Printf("CMCC light ring: %v", err)
			lastError = now
		}
		cmccRing.Unlock()
	}
}

func toggleReceiverPlayback() {
	local := currentMusic()
	if rustMixer {
		var states map[string]receiver
		if local.State != "playing" && local.State != "loading" {
			states = mediaStatus()
		}
		target := s1PlaybackTarget(local, states)
		if target == 0 {
			return
		}
		action := byte('P')
		if target > 4 {
			action = 'R'
		}
		name, cmd := voicePlayback(action, local, states)
		if cmd == "" {
			return
		}
		var err error
		if name == "queue" {
			err = controlMusic(cmd, 0)
		} else {
			err = remotePlayback(name, cmd)
		}
		s1TracePlayback("key-164", name, action, err)
		return
	}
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
					log.Printf("CMCC play/pause: %v", err)
				}
				return
			}
		}
	}
}
