// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

const s1RingLEDs = 12

// Zero-based PWM groups, clockwise from the LED immediately to the right of the top microphone.
var s1RingPWMByPosition = [s1RingLEDs]int{3, 2, 1, 0, 11, 10, 9, 8, 7, 6, 5, 4}

var s1Ring struct {
	sync.Mutex
	settings    s1RingSettings
	volume      int
	volumeUntil time.Time
	bootAt      time.Time
	bootUntil   time.Time
	voicePhase  string
	direction   *float64
	display     [s1RingLEDs][3]int
	initialized bool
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
}

var s1DefaultRing = s1RingSettings{
	Enabled: true, Style: "level", Brightness: 100, Volume: true, Boot: true, Standby: true, Idle: [3]int{0, 0, 18},
}
var s1AnalyzeMusic atomic.Bool

func s1RingPreferences() s1RingSettings {
	s1Ring.Lock()
	defer s1Ring.Unlock()
	return s1Ring.settings
}

func loadS1Ring() {
	s1Ring.settings = s1DefaultRing
	if data, err := os.ReadFile(filepath.Join(configDir, "ring.json")); err == nil {
		saved := s1DefaultRing
		if json.Unmarshal(data, &saved) == nil && saved.valid() {
			s1Ring.settings = saved
		}
	}
	s1AnalyzeMusic.Store(s1Ring.settings.Enabled && s1Ring.settings.Visualizer)
	if marker, err := os.OpenFile("/run/cmcc-s1-ring-started", os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600); err == nil {
		marker.Close()
		s1Ring.bootAt = time.Now()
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
	for light, colorValues := range lights {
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

func followS1Ring() {
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	var lastError time.Time
	for now := range ticker.C {
		phase := s1VoicePhase()
		audio, _ := s1Snapshot()
		if audio.MicMuted {
			phase = ""
		}
		var direction *float64
		if phase == "listening" {
			direction = s1RecentVoiceDirection(now)
		}
		var rgb [3]int
		switch phase {
		case "listening":
			rgb = [3]int{0, 52, 64}
		case "thinking":
			rgb = [3]int{26, 0, 52}
		case "speaking":
			rgb = [3]int{0, 30, 64}
		default:
			phase = ""
		}
		s1Ring.Lock()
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
			if prefs.Boot {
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
			lights = s1VolumeLights(s1Ring.volume)
		case audio.MicMuted:
			lights = s1VoiceLights([3]int{48, 0, 0}, nil)
		default:
			lights = s1IdleOrMusicLights(now, prefs, playing, audio.MediaMuted)
		}
		for i := range lights {
			for channel, value := range lights[i] {
				lights[i][channel] = (value*prefs.Brightness + 50) / 100
			}
		}
		if err := writeS1Lights(lights); err != nil && now.Sub(lastError) > 5*time.Second {
			log.Printf("S1 light ring: %v", err)
			lastError = now
		}
		s1Ring.Unlock()
	}
}

func listenS1Keys() {
	inputs, err := filepath.Glob("/sys/class/input/event*")
	if err != nil {
		log.Printf("S1 keys: %v", err)
		return
	}
	for _, input := range inputs {
		if read(filepath.Join(input, "device/name")) != "keys" {
			continue
		}
		if err := readS1Keys(filepath.Join("/dev/input", filepath.Base(input))); err != nil {
			log.Printf("S1 keys: %v", err)
		}
		return
	}
}

const (
	s1KeyVolumeDown = 114
	s1KeyVolumeUp   = 115
	s1KeyPlayPause  = 164
	s1KeyPhone      = 169
	s1KeyMicMute    = 248
	s1KeyQuietTime  = 75 * time.Millisecond
	s1KeyMinHold    = 55 * time.Millisecond
	s1KeyHoldFlag   = 1 << 15
)

type s1KeyEvent struct {
	at    time.Duration
	code  uint16
	value uint32
}

type s1KeyContact struct {
	active, best uint16
	down, held   time.Duration
}

func (c *s1KeyContact) observe(event s1KeyEvent) {
	if event.value == 1 {
		c.active, c.down = event.code, event.at
	} else if event.value == 0 && c.active == event.code {
		if held := event.at - c.down; held > c.held {
			c.best, c.held = c.active, held
		}
		c.active = 0
	}
}

func (c s1KeyContact) key() uint16 {
	if c.held < s1KeyMinHold {
		return 0
	}
	switch c.best {
	case s1KeyPlayPause:
		if c.held >= 3500*time.Millisecond {
			return c.best | s1KeyHoldFlag
		}
	case s1KeyPhone:
		if c.held >= 6*time.Second {
			return c.best | s1KeyHoldFlag
		}
	case s1KeyMicMute:
		if c.held >= 8*time.Second {
			return c.best | s1KeyHoldFlag
		}
	}
	return c.best
}

func readS1Keys(path string) error {
	input, err := os.Open(path)
	if err != nil {
		return err
	}
	defer input.Close()
	events := make(chan s1KeyEvent, 32)
	done := make(chan error, 1)
	go func() {
		defer close(events)
		var raw [24]byte // Linux ARM64 input_event with a 16-byte timestamp.
		for {
			if _, err := io.ReadFull(input, raw[:]); err != nil {
				done <- err
				return
			}
			if binary.LittleEndian.Uint16(raw[16:18]) != 1 { // EV_KEY
				continue
			}
			events <- s1KeyEvent{
				at: time.Duration(binary.LittleEndian.Uint64(raw[:8]))*time.Second +
					time.Duration(binary.LittleEndian.Uint64(raw[8:16]))*time.Microsecond,
				code:  binary.LittleEndian.Uint16(raw[18:20]),
				value: binary.LittleEndian.Uint32(raw[20:24]),
			}
		}
	}()
	actions := make(chan uint16, 32)
	defer close(actions)
	go func() {
		for code := range actions {
			handleS1Key(code)
		}
	}()
	var contact s1KeyContact
	var quiet <-chan time.Time
	for {
		select {
		case event, ok := <-events:
			if !ok {
				return <-done
			}
			contact.observe(event)
			quiet = nil
			if contact.active == 0 && contact.best != 0 {
				// The ADC ladder can cross another key on the way to idle.
				// Commit the longest hold once the whole contact has ended.
				quiet = time.After(s1KeyQuietTime)
			}
		case <-quiet:
			if code := contact.key(); code != 0 {
				actions <- code
			}
			contact = s1KeyContact{}
			quiet = nil
		}
	}
}

func handleS1Key(code uint16) {
	var err error
	switch code {
	case s1KeyVolumeDown:
		err = changeS1Audio("volume-step", -1, nil)
	case s1KeyVolumeUp:
		err = changeS1Audio("volume-step", 1, nil)
	case s1KeyMicMute:
		err = changeS1Audio("mic", 2, nil)
	case s1KeyPlayPause:
		toggleReceiverPlayback()
	case s1KeyPhone:
		err = sendS1VoiceControl("CMCC_WAKE")
	case s1KeyPlayPause | s1KeyHoldFlag:
		err = toggleS1BluetoothPower()
	case s1KeyPhone | s1KeyHoldFlag:
		err = startS1Provisioning()
	case s1KeyMicMute | s1KeyHoldFlag:
		err = requestS1FactoryReset()
	}
	if err != nil {
		log.Printf("S1 key action: %v", err)
	}
}

func toggleReceiverPlayback() {
	states := mediaStatus()
	for _, status := range []struct{ state, action string }{{"playing", "Pause"}, {"paused", "Play"}} {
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
