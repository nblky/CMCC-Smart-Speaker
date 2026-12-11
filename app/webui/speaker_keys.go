// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"time"
)

func listenSpeakerKeys() {
	inputs, _ := filepath.Glob("/sys/class/input/event*")
	for _, input := range inputs {
		name := read(filepath.Join(input, "device/name"))
		adc := model == "CMCC-S1" && name == "keys"
		sl1 := model == "CMCC-SL1" && (name == "matrix-keypad" || name == "gpio-keys")
		mini := model == "MINI-S1" && name == "MINI-S1 touch keys"
		if !adc && !sl1 && !mini {
			continue
		}
		path := filepath.Join("/dev/input", filepath.Base(input))
		go func() {
			if err := readSpeakerKeys(path, adc); err != nil {
				log.Printf("%s keys %s: %v", model, path, err)
			}
		}()
	}
}

const (
	s1KeyVolumeDown           = 114
	s1KeyVolumeUp             = 115
	s1KeyPlayPause            = 164
	s1KeyPhone                = 169
	s1KeyMicMute              = 248
	s1KeyQuietTime            = 75 * time.Millisecond
	s1KeyDirectionTail        = 180 * time.Millisecond
	sl1VolumeCueDirectionHold = 760 * time.Millisecond
	s1KeyMinHold              = 55 * time.Millisecond
	miniFactoryResetHold      = 8 * time.Second
	speakerKeyProvision       = 1 << 14
	s1KeyHoldFlag             = 1 << 15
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
	return speakerKeyGesture(c.best, c.held)
}

func speakerKeyGesture(code uint16, held time.Duration) uint16 {
	switch code {
	case s1KeyPlayPause:
		if held >= 3500*time.Millisecond {
			return code | s1KeyHoldFlag
		}
	case s1KeyPhone:
		if held >= 6*time.Second {
			return speakerKeyProvision
		}
	case s1KeyMicMute:
		if model == "CMCC-SL1" {
			if held >= 6*time.Second {
				return speakerKeyProvision
			}
		} else if model != "MINI-S1" && held >= 8*time.Second {
			return code | s1KeyHoldFlag
		}
	}
	return code
}

type miniResetKeys struct {
	micDown, playDown bool
	suppress          bool
}

func (keys *miniResetKeys) observe(event s1KeyEvent) bool {
	if event.value > 1 {
		return false
	}
	switch event.code {
	case s1KeyMicMute:
		keys.micDown = event.value == 1
	case s1KeyPlayPause:
		keys.playDown = event.value == 1
	default:
		return false
	}
	// Once the buttons overlap, consume both gestures through their releases.
	swallow := keys.suppress || (keys.micDown && keys.playDown)
	keys.suppress = swallow && (keys.micDown || keys.playDown)
	return swallow
}

func readSpeakerKeys(path string, adc bool) error {
	input, err := os.Open(path)
	if err != nil {
		return err
	}
	defer input.Close()
	events := make(chan s1KeyEvent, 32)
	done := make(chan error, 1)
	go func() {
		defer close(events)
		// Evdev uses two native-long timestamp fields, including on MIPS32
		// where the kernel's evdev ABI still has an 8-byte timestamp.
		const wordSize = strconv.IntSize / 8
		var raw [2*wordSize + 8]byte
		getTime := func(field []byte) time.Duration {
			if wordSize == 4 {
				return time.Duration(binary.LittleEndian.Uint32(field))
			}
			return time.Duration(binary.LittleEndian.Uint64(field))
		}
		dropping := false
		for {
			if _, err := io.ReadFull(input, raw[:]); err != nil {
				done <- err
				return
			}
			typ := binary.LittleEndian.Uint16(raw[2*wordSize:])
			code := binary.LittleEndian.Uint16(raw[2*wordSize+2:])
			if typ == 0 && code == 3 { // SYN_DROPPED
				events <- s1KeyEvent{}
				dropping = true
			}
			if dropping {
				if typ == 0 && code == 0 {
					dropping = false
				}
				continue
			}
			if typ != 1 { // EV_KEY
				continue
			}
			value := binary.LittleEndian.Uint32(raw[2*wordSize+4:])
			if model == "MINI-S1" && value <= 1 {
				log.Printf("MINI-S1 touch key %d value %d", code, value)
			}
			if value == 0 || value == 1 {
				switch code {
				case s1KeyVolumeDown, s1KeyVolumeUp, s1KeyPlayPause, s1KeyPhone, s1KeyMicMute:
					// Nearby microphones pick up the contact and case vibration.
					suppressSpeakerDirection(s1KeyDirectionTail)
				}
			}
			events <- s1KeyEvent{
				at: getTime(raw[:wordSize])*time.Second +
					getTime(raw[wordSize:2*wordSize])*time.Microsecond,
				code: code, value: value,
			}
		}
	}()
	actions := make(chan uint16, 32)
	defer close(actions)
	go func() {
		for code := range actions {
			handleSpeakerKey(code)
		}
	}()
	pressed := make(map[uint16]time.Duration)
	var contact s1KeyContact
	var quiet <-chan time.Time
	var resetKeys miniResetKeys
	var resetTimer *time.Timer
	var resetDeadline <-chan time.Time
	stopResetTimer := func() {
		if resetTimer != nil {
			resetTimer.Stop()
			resetTimer, resetDeadline = nil, nil
		}
	}
	defer stopResetTimer()
	for {
		select {
		case event, ok := <-events:
			if !ok {
				return <-done
			}
			if event.code == 0 {
				clear(pressed)
				stopResetTimer()
				resetKeys = miniResetKeys{}
				contact = s1KeyContact{}
				quiet = nil
				continue
			}
			if !adc {
				if model == "MINI-S1" && resetKeys.observe(event) {
					delete(pressed, s1KeyMicMute)
					delete(pressed, s1KeyPlayPause)
					if !resetKeys.micDown || !resetKeys.playDown {
						stopResetTimer()
					} else if resetTimer == nil {
						resetTimer = time.NewTimer(miniFactoryResetHold)
						resetDeadline = resetTimer.C
					}
					continue
				}
				if code := discreteKey(pressed, event); code != 0 {
					actions <- code
				}
				continue
			}
			contact.observe(event)
			quiet = nil
			if contact.active == 0 && contact.best != 0 {
				// The ADC ladder can cross another key on the way to idle.
				// Commit the longest hold once the whole contact has ended.
				quiet = time.After(s1KeyQuietTime)
			}
		case <-resetDeadline:
			resetDeadline = nil
			go func() {
				if err := requestSpeakerFactoryReset(); err != nil {
					log.Printf("MINI-S1 factory reset: %v", err)
				}
			}()
		case <-quiet:
			if code := contact.key(); code != 0 {
				actions <- code
			}
			contact = s1KeyContact{}
			quiet = nil
		}
	}
}

// GPIO, matrix and capacitive keys are independent.
func discreteKey(pressed map[uint16]time.Duration, event s1KeyEvent) uint16 {
	switch event.code {
	case s1KeyVolumeDown, s1KeyVolumeUp, s1KeyMicMute, s1KeyPlayPause, s1KeyPhone:
	default:
		return 0
	}
	switch event.value {
	case 1:
		pressed[event.code] = event.at
	case 0:
		down, ok := pressed[event.code]
		delete(pressed, event.code)
		if ok && event.at >= down {
			return speakerKeyGesture(event.code, event.at-down)
		}
	}
	return 0
}

func handleSpeakerKey(code uint16) {
	var err error
	if model == "MINI-S1" && !usesSharedVolume() {
		return
	}
	if model == "CMCC-SL1" {
		switch code {
		case s1KeyVolumeDown, s1KeyVolumeUp, s1KeyMicMute, s1KeyPlayPause:
			if (code == s1KeyVolumeDown || code == s1KeyVolumeUp) && s1SoundPreferences().Operation {
				// The panel delays the 250 ms volume cue until after the gain change.
				suppressSpeakerDirection(sl1VolumeCueDirectionHold)
			}
			var result json.RawMessage
			result, err = panel(fmt.Sprintf("key %d", code))
			if err == nil && (code == s1KeyVolumeDown || code == s1KeyVolumeUp) {
				var state struct{ SliderPercent int }
				if json.Unmarshal(result, &state) == nil {
					showS1VolumeRing(sl1LightStep(state.SliderPercent))
				}
			}
			if err != nil {
				log.Printf("SL1 panel key: %v", err)
			}
			return
		}
	}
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
		if model == "MINI-S1" {
			triggerMiniWake(true)
		} else {
			err = sendS1VoiceControl("CMCC_WAKE")
		}
	case s1KeyPlayPause | s1KeyHoldFlag:
		err = toggleS1BluetoothPower()
	case speakerKeyProvision:
		err = startS1Provisioning()
	case s1KeyMicMute | s1KeyHoldFlag:
		err = requestSpeakerFactoryReset()
	}
	if err != nil {
		log.Printf("%s key action: %v", model, err)
	}
}
