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
		mini := model == miniModel && name == "MINI S1I touch keys"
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
	cmccKeyVolumeDown         = 114
	cmccKeyVolumeUp           = 115
	cmccKeyPlayPause          = 164
	cmccKeyPhone              = 169
	cmccKeyMicMute            = 248
	cmccKeyQuietTime          = 75 * time.Millisecond
	cmccKeyDirectionTail      = 180 * time.Millisecond
	sl1VolumeCueDirectionHold = 760 * time.Millisecond
	cmccKeyMinHold            = 55 * time.Millisecond
	miniFactoryResetHold      = 8 * time.Second
	speakerKeyProvision       = 1 << 14
	cmccKeyHoldFlag           = 1 << 15
)

type cmccKeyEvent struct {
	at    time.Duration
	code  uint16
	value uint32
}

type cmccKeyContact struct {
	active, best uint16
	down, held   time.Duration
}

func (c *cmccKeyContact) observe(event cmccKeyEvent) {
	if event.value == 1 {
		c.active, c.down = event.code, event.at
	} else if event.value == 0 && c.active == event.code {
		if held := event.at - c.down; held > c.held {
			c.best, c.held = c.active, held
		}
		c.active = 0
	}
}

func (c cmccKeyContact) key() uint16 {
	if c.held < cmccKeyMinHold {
		return 0
	}
	return speakerKeyGesture(c.best, c.held)
}

func speakerKeyGesture(code uint16, held time.Duration) uint16 {
	switch code {
	case cmccKeyPlayPause:
		if held >= 3500*time.Millisecond {
			return code | cmccKeyHoldFlag
		}
	case cmccKeyPhone:
		if held >= 6*time.Second {
			return speakerKeyProvision
		}
	case cmccKeyMicMute:
		if model == "CMCC-SL1" {
			if held >= 6*time.Second {
				return speakerKeyProvision
			}
		} else if model != miniModel && held >= 8*time.Second {
			return code | cmccKeyHoldFlag
		}
	}
	return code
}

type miniResetKeys struct {
	micDown, playDown bool
	suppress          bool
}

func (keys *miniResetKeys) observe(event cmccKeyEvent) bool {
	if event.value > 1 {
		return false
	}
	switch event.code {
	case cmccKeyMicMute:
		keys.micDown = event.value == 1
	case cmccKeyPlayPause:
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
	events := make(chan cmccKeyEvent, 32)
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
				events <- cmccKeyEvent{}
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
			if model == miniModel && value <= 1 {
				log.Printf("MINI S1I touch key %d value %d", code, value)
			}
			if value == 0 || value == 1 {
				switch code {
				case cmccKeyVolumeDown, cmccKeyVolumeUp, cmccKeyPlayPause, cmccKeyPhone, cmccKeyMicMute:
					// Nearby microphones pick up the contact and case vibration.
					suppressSpeakerDirection(cmccKeyDirectionTail)
				}
			}
			events <- cmccKeyEvent{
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
	var contact cmccKeyContact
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
				contact = cmccKeyContact{}
				quiet = nil
				continue
			}
			if !adc {
				if model == miniModel && resetKeys.observe(event) {
					delete(pressed, cmccKeyMicMute)
					delete(pressed, cmccKeyPlayPause)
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
				quiet = time.After(cmccKeyQuietTime)
			}
		case <-resetDeadline:
			resetDeadline = nil
			go func() {
				if err := requestSpeakerFactoryReset(); err != nil {
					log.Printf("MINI S1I factory reset: %v", err)
				}
			}()
		case <-quiet:
			if code := contact.key(); code != 0 {
				actions <- code
			}
			contact = cmccKeyContact{}
			quiet = nil
		}
	}
}

// GPIO, matrix and capacitive keys are independent.
func discreteKey(pressed map[uint16]time.Duration, event cmccKeyEvent) uint16 {
	switch event.code {
	case cmccKeyVolumeDown, cmccKeyVolumeUp, cmccKeyMicMute, cmccKeyPlayPause, cmccKeyPhone:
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
	if code == cmccKeyPlayPause && speakerClock.silence() {
		return
	}
	if model == "CMCC-S1" && voicePrint.isEnrolling() &&
		(code == cmccKeyPlayPause || code == cmccKeyPlayPause|cmccKeyHoldFlag) {
		voicePrint.cancelEnrollWithVoice()
		return
	}
	var err error
	if model == miniModel && !usesSharedVolume() {
		return
	}
	if model == "CMCC-SL1" {
		switch code {
		case cmccKeyVolumeDown, cmccKeyVolumeUp, cmccKeyMicMute, cmccKeyPlayPause:
			if (code == cmccKeyVolumeDown || code == cmccKeyVolumeUp) && cmccSoundPreferences().Operation {
				// The panel delays the 250 ms volume cue until after the gain change.
				suppressSpeakerDirection(sl1VolumeCueDirectionHold)
			}
			var result json.RawMessage
			result, err = panel(fmt.Sprintf("key %d", code))
			if err == nil && (code == cmccKeyVolumeDown || code == cmccKeyVolumeUp) {
				var state struct{ SliderPercent int }
				if json.Unmarshal(result, &state) == nil {
					showCMCCVolumeRing(sl1LightStep(state.SliderPercent))
				}
			}
			if err != nil {
				log.Printf("SL1 panel key: %v", err)
			}
			return
		}
	}
	switch code {
	case cmccKeyVolumeDown:
		err = changeCMCCAudio("volume-step", -1, nil)
	case cmccKeyVolumeUp:
		err = changeCMCCAudio("volume-step", 1, nil)
	case cmccKeyMicMute:
		err = changeCMCCAudio("mic", 2, nil)
	case cmccKeyPlayPause:
		toggleReceiverPlayback()
	case cmccKeyPhone:
		if model == miniModel {
			triggerMiniWake(true)
		} else if model == "CMCC-S1" && aiAssistantActive() {
			err = aiAssistant.startVoiceSession("button")
		} else {
			err = sendCMCCVoiceControl("CMCC_WAKE")
		}
	case cmccKeyPlayPause | cmccKeyHoldFlag:
		if model == "CMCC-S1" {
			err = voicePrint.startButtonGuidedEnroll()
		} else {
			err = toggleCMCCBluetoothPower()
		}
	case speakerKeyProvision:
		err = startCMCCProvisioning()
	case cmccKeyMicMute | cmccKeyHoldFlag:
		err = requestSpeakerFactoryReset()
	}
	if err != nil {
		log.Printf("%s key action: %v", model, err)
	}
}
