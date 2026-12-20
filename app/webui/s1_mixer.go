// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"os"
	"syscall"
	"time"
)

// The image chooses the owner at boot. Loss of a socket must never promote Go.
var rustMixer = model == "CMCC-S1" && exists("/etc/cmcc-s1-rust-mixer")
var legacyMixerLock *os.File

const s1MicGate = "/run/cmcc-mic-muted"

// C++ monitors the gate independently of ALSA. A failed or late mixer reply
// must not enable voice capture. Only the state owner may lift the gate.
func s1ApplyMic(muted bool) error {
	if err := os.WriteFile(s1MicGate, nil, 0600); err != nil {
		return err
	}
	if muted {
		return s1MixerAck('M', 1)
	}
	if err := s1MixerAck('M', 0); err != nil {
		return err
	}
	return os.Remove(s1MicGate)
}

func claimS1Mixer() {
	f, err := os.OpenFile("/run/cmcc-s1-mixer.lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		log.Fatal(err)
	}
	if err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		log.Fatalf("S1 mixer already owned: %v", err)
	}
	legacyMixerLock = f // held until process exit
}

// Send one bounded frame. No fallback or retry after an ambiguous result.
func s1MixerRequest(request, response []byte, timeout time.Duration) (int, error) {
	deadline := time.Now().Add(timeout)
	conn, err := net.DialTimeout("unix", "/run/cmcc-sserverd/mixer.sock", min(200*time.Millisecond, timeout))
	if err != nil {
		return 0, err
	}
	defer conn.Close()
	if err = conn.SetDeadline(deadline); err != nil {
		return 0, err
	}
	if _, err = conn.Write(request); err != nil {
		return 0, err
	}
	if err = conn.(*net.UnixConn).CloseWrite(); err != nil {
		return 0, err
	}
	// Reserve a sentinel byte for detecting trailing data, also on short replies.
	n, err := io.ReadFull(conn, response)
	if err != io.ErrUnexpectedEOF || n == 0 || response[0] != '+' {
		return 0, errors.New("S1 mixer request failed")
	}
	return n, nil
}

func s1MixerAck(control, value byte) error {
	var ack [2]byte
	timeout := 2500 * time.Millisecond
	if control == 'F' {
		timeout = 40 * time.Millisecond
	}
	_, err := s1MixerRequest([]byte{control, value}, ack[:], timeout)
	return err
}

func s1Flag(v bool) byte {
	if v {
		return 1
	}
	return 0
}

// Rust computes the target and only acknowledges it after stereo readback.
// The caller serializes this exchange with revision checks and publication.
func s1MediaRequest(frame []byte, micMuted bool) (cmccAudioState, error) {
	var buf [6]byte
	n, err := s1MixerRequest(frame, buf[:], 2500*time.Millisecond)
	if err != nil {
		return cmccAudioState{}, err
	}
	return s1MediaReply(buf[:n], micMuted)
}

func s1MediaReply(reply []byte, micMuted bool) (cmccAudioState, error) {
	if len(reply) == 5 && reply[0] == '+' && reply[2] > 0 && reply[2] <= 100 && reply[4] <= 1 {
		state := cmccAudioState{Level: int(reply[1]), Percent: int(reply[2]), Step: int(reply[3]), MediaMuted: reply[4] == 1, MicMuted: micMuted}
		if state.Level == state.audiblePercent() && state.Step == cmccVolumeStep(state.Percent) {
			return state, nil
		}
	}
	return cmccAudioState{}, errors.New("invalid S1 media reply")
}

func s1BootFrame(data []byte, initial int) ([]byte, bool) {
	var saved cmccAudioState
	if data != nil {
		var decoded *cmccAudioState
		if json.Unmarshal(data, &decoded) != nil || decoded == nil {
			saved.MicMuted = true
		} else {
			saved = *decoded
		}
	}
	if saved.Percent < 1 || saved.Percent > 100 {
		saved.Percent = 0
	}
	if saved.Step < 1 || saved.Step > len(cmccGainSteps) {
		saved.Step = 0
	}
	if initial < 0 || initial > 100 {
		initial = 0
	}
	return []byte{'B', byte(saved.Percent), byte(saved.Step), s1Flag(saved.MediaMuted), byte(initial)}, saved.MicMuted
}

func s1LoadVolume() cmccAudioState {
	data, err := os.ReadFile(configDir + "/audio.json")
	if err != nil && !os.IsNotExist(err) {
		data = []byte{}
	} // unreadable settings keep the mic closed
	frame, mic := s1BootFrame(data, userEQ.Initial)
	state, err := s1MediaRequest(frame, mic)
	if err != nil {
		log.Printf("CMCC startup volume: %v", err)
		// S40 starts muted. Do not try a second hardware path on timeout.
		return cmccAudioState{Percent: cmccStepPercent(4), Step: 4, MediaMuted: true, MicMuted: mic}
	}
	return state
}

var s1Sources = [...]string{"", "web", "sserverd", "tr-volume", "socket", "airplay", "bluetooth", "esphome", "sendspin", "local-voice"}
var s1Phases = [...]string{"offline", "idle", "listening", "thinking", "speaking", "error"}

func s1MediaFrame(state cmccAudioState, action string, value int, origin volumeOrigin) ([]byte, error) {
	invalid := errors.New("invalid S1 media command")
	if state.Percent < 1 || state.Percent > 100 {
		return nil, invalid
	}
	frame := []byte{'P', byte(state.Percent), s1Flag(state.MediaMuted), 0, 0, 0, 0, 0, 0, 0}
	if origin.name == "local-voice" {
		if action != "voice-step" || origin.held != 0 || (value != 1 && value != -1) || state.MicMuted || state.MediaMuted {
			return nil, invalid
		}
		frame[3], frame[4], frame[5] = 9, 'J', s1Flag(value == 1)
		return frame, nil
	}
	if action == "volume-step" {
		switch {
		case origin.name == "key-114" && value == -1:
			frame[3] = 114
		case origin.name == "key-115" && value == 1:
			frame[3] = 115
		default:
			return nil, invalid
		}
		ms := origin.held.Milliseconds()
		if origin.held < cmccKeyMinHold || ms > 1<<32-1 {
			return nil, invalid
		}
		frame[4] = 'K'
		binary.LittleEndian.PutUint32(frame[6:], uint32(ms))
		return frame, nil
	}
	for i, name := range s1Sources {
		if name == origin.name {
			frame[3] = byte(i)
			break
		}
	}
	if frame[3] == 0 || origin.held != 0 || value < 0 {
		return nil, invalid
	}
	switch {
	case action == "volume-percent" && value <= 100:
		frame[4] = 'V'
	case action == "volume" && value < len(cmccGainSteps):
		frame[4] = 'S'
	case action == "media-mute" && value <= 1:
		frame[4] = 'M'
	default:
		return nil, invalid
	}
	frame[5] = byte(value)
	return frame, nil
}

// Only the verified C++ satellite may submit these frames. Unlike the text
// socket, L1 has no step, sync, arbitrary source, or microphone operation.
func s1SatelliteMedia(frame []byte) (string, int, volumeOrigin, error) {
	bad := errors.New("invalid S1 satellite media command")
	if len(frame) != 5 || frame[0] != 'L' || frame[1] != '1' {
		return "", 0, volumeOrigin{}, bad
	}
	var origin volumeOrigin
	switch frame[2] {
	case 'E':
		origin.name = "esphome"
	case 'S':
		origin.name = "sendspin"
	default:
		return "", 0, volumeOrigin{}, bad
	}
	value := int(frame[4])
	switch {
	case frame[3] == 'V' && value <= 100:
		return "volume-percent", value, origin, nil
	case frame[3] == 'M' && value <= 1:
		return "media-mute", value, origin, nil
	}
	return "", 0, volumeOrigin{}, bad
}

func s1SatelliteCommand(frame []byte) error {
	action, value, origin, err := s1SatelliteMedia(frame)
	if err != nil {
		return err
	}
	return changeCMCCAudio(action, value, nil, origin)
}
