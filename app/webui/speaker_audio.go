// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"net"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

type cmccAudioState struct {
	Level      int  `json:"level"`
	Percent    int  `json:"percent"`
	Step       int  `json:"step"`
	MediaMuted bool `json:"mediaMuted"`
	MicMuted   bool `json:"micMuted"`
}

var cmccAudio struct {
	sync.Mutex
	cmccAudioState
	revision   uint64
	save       *time.Timer
	micPending bool // software gate is closed, ALSA mute still unconfirmed
}

// Preserve the speaker's gain curve while exposing 12 evenly spaced steps
// to receivers and sliders.
var cmccGainSteps = [...]int{25, 33, 40, 48, 60, 69, 74, 80, 86, 92, 94, 100}

func cmccVolumeStep(percent int) int {
	if percent == 0 {
		return 0
	}
	return max(1, (percent*len(cmccGainSteps)+50)/100)
}

func cmccStepPercent(step int) int {
	return (step*100 + len(cmccGainSteps)/2) / len(cmccGainSteps)
}

func (s cmccAudioState) audibleStep() int {
	if s.MediaMuted {
		return 0
	}
	return s.Step
}

const (
	cmccStartupPrompt = "startup_ring"
	cmccVolumePrompt  = "adjust_volume"
	cmccWakePrompt    = "wakeup_response_1"
)

type cmccPromptQueue struct {
	sync.Mutex
	voice []string
	beep  bool
}

var cmccPrompts cmccPromptQueue
var cmccPromptReady = make(chan struct{}, 1)

func cmccSnapshot() (cmccAudioState, uint64) {
	cmccAudio.Lock()
	defer cmccAudio.Unlock()
	return cmccAudio.cmccAudioState, cmccAudio.revision
}

func (s cmccAudioState) audiblePercent() int {
	if s.MediaMuted {
		return 0
	}
	return s.Percent
}

func cmccVolumeMixer(percent int) int {
	if percent == 0 {
		return 0
	}
	// Interpolate between the existing hardware-key gain points.
	lowerPercent, lowerGain := 0, 0.
	for i, gain := range cmccGainSteps {
		upperPercent := cmccStepPercent(i + 1)
		// The speaker curve is −60 to −20 dB through 50%, then −20 to 0 dB.
		upperGain := float64(min(gain, 50)*8 + max(0, gain-50)*4)
		if percent <= upperPercent {
			offset := lowerGain + (upperGain-lowerGain)*float64(percent-lowerPercent)/float64(upperPercent-lowerPercent)
			return int(math.Round(offset * 255 / 600))
		}
		lowerPercent, lowerGain = upperPercent, upperGain
	}
	return 255
}

func cmccKeyVolume(percent, direction int) int {
	step := cmccVolumeStep(percent)
	boundary := cmccStepPercent(step)
	if direction > 0 && boundary <= percent || direction < 0 && boundary >= percent {
		step += direction
	}
	return cmccStepPercent(min(len(cmccGainSteps), max(0, step)))
}

func cmccApplyVolume(s cmccAudioState) error {
	if rustMixer {
		return errors.New("legacy media writer disabled")
	}
	device := "hw:CMCCS1"
	if model == miniModel {
		device = "hw:0"
	}
	_, err := command(2, "amixer", "-q", "-D", device, "cset",
		"name=CMCC Media Playback Volume", strconv.Itoa(cmccVolumeMixer(s.audiblePercent())))
	return err
}

func cmccApplyMic(muted bool) error {
	if rustMixer {
		return s1ApplyMic(muted)
	}
	if model == miniModel {
		muteMiniWake(muted)
		return nil
	}
	value := "1"
	if muted {
		value = "0"
	}
	if _, err := command(2, "amixer", "-q", "-D", "hw:CMCCS1", "cset",
		"name=CMCC Mic Capture Switch", value); err != nil {
		return err
	}
	const marker = "/run/cmcc-mic-muted"
	if muted {
		return os.WriteFile(marker, nil, 0600)
	}
	if err := os.Remove(marker); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// Commit both changes and their revision under the same lock for keys and receivers.
func changeCMCCAudio(action string, value int, expectedRevision *uint64, origin volumeOrigin) error {
	cmccAudio.Lock()
	defer cmccAudio.Unlock()
	if expectedRevision != nil && *expectedRevision != cmccAudio.revision {
		return errors.New("volume changed concurrently")
	}
	state := cmccAudio.cmccAudioState
	if rustMixer && action != "mic" {
		frame, err := s1MediaFrame(state, action, value, origin)
		if err != nil {
			return err
		}
		state, err = s1MediaRequest(frame, state.MicMuted)
		if err != nil {
			return err
		}
	} else {
		switch action {
		case "volume":
			if value < 0 || value >= len(cmccGainSteps) {
				return errors.New("invalid volume step")
			}
			value = cmccStepPercent(value + 1)
			fallthrough
		case "volume-percent":
			if value < 0 || value > 100 {
				return errors.New("volume must be 0–100")
			}
		case "volume-step":
			value = cmccKeyVolume(state.audiblePercent(), value)
		case "media-mute", "mic":
			if value != 0 && value != 1 && !(action == "mic" && value == 2) {
				return errors.New("expected 0 or 1")
			}
			if action == "mic" {
				state.MicMuted = value == 1 || value == 2 && !state.MicMuted
			} else {
				state.MediaMuted = value == 1
			}
		default:
			return errors.New("invalid audio command")
		}
		if action == "volume" || action == "volume-percent" || action == "volume-step" {
			state.MediaMuted = value == 0
			if value != 0 {
				state.Percent = value
				state.Step = cmccVolumeStep(value)
			}
		}
		state.Level = state.audiblePercent()
	}
	if state == cmccAudio.cmccAudioState && !(action == "mic" && cmccAudio.micPending) {
		if action != "mic" {
			sendCMCCHAState(state)
		}
		if action == "volume-step" {
			// Preserve accepted key presses even at the volume limit.
			if !rustMixer {
				s1AudioHistory.record(origin, state.Level, state.Level)
			}
			showCMCCVolumeRing(state.audibleStep())
			if model == miniModel {
				playCMCCPrompt(cmccVolumePrompt)
			}
		}
		return nil
	}
	if action == "mic" {
		if err := cmccApplyMic(state.MicMuted); err != nil {
			if rustMixer && exists(s1MicGate) {
				cmccAudio.micPending = true
				cmccAudio.MicMuted = true
				scheduleCMCCAudioSaveLocked()
			}
			return err
		}
		cmccAudio.micPending = false
		if state.MicMuted {
			playCMCCPrompt("go_to_sleep_hand_1")
		} else {
			playCMCCPrompt("cancel_sleep")
		}
	} else {
		if !rustMixer {
			if err := cmccApplyVolume(state); err != nil {
				return err
			}
			s1AudioHistory.record(origin, cmccAudio.Level, state.Level)
		}
		cmccAudio.revision++
		sendCMCCHAState(state)
		showCMCCVolumeRing(state.audibleStep())
		if action == "volume-step" {
			playCMCCPrompt(cmccVolumePrompt)
		}
	}
	cmccAudio.cmccAudioState = state
	scheduleCMCCAudioSaveLocked()
	return nil
}

func scheduleCMCCAudioSaveLocked() {
	if cmccAudio.save != nil {
		cmccAudio.save.Stop()
	}
	cmccAudio.save = time.AfterFunc(600*time.Millisecond, func() {
		cmccAudio.Lock()
		defer cmccAudio.Unlock()
		data, _ := json.Marshal(cmccAudio.cmccAudioState)
		if err := saveSetting("audio.json", data); err != nil {
			log.Printf("CMCC audio settings: %v", err)
		}
	})
}

func (s cmccSoundSettings) promptEnabled(name string) bool {
	switch name {
	case cmccStartupPrompt:
		return s.Startup
	case cmccWakePrompt:
		return s.Wake
	default:
		return s.Operation
	}
}

func playCMCCPrompt(name string) bool {
	if (model != "CMCC-S1" && model != miniModel) || !cmccSoundPreferences().promptEnabled(name) {
		return false
	}
	cmccPrompts.enqueue(name)
	select {
	case cmccPromptReady <- struct{}{}:
	default:
	}
	return true
}

func (q *cmccPromptQueue) enqueue(name string) {
	q.Lock()
	defer q.Unlock()
	if name == cmccVolumePrompt {
		q.beep = true
		return
	}
	if name == "go_to_sleep_hand_1" || name == "cancel_sleep" {
		q.voice = slices.DeleteFunc(q.voice, func(pending string) bool {
			return pending == "go_to_sleep_hand_1" || pending == "cancel_sleep"
		})
	}
	if !slices.Contains(q.voice, name) {
		q.voice = append(q.voice, name)
	}
}

func (q *cmccPromptQueue) next() string {
	q.Lock()
	defer q.Unlock()
	if len(q.voice) != 0 {
		name := q.voice[0]
		q.voice = slices.Delete(q.voice, 0, 1)
		return name
	}
	if q.beep {
		q.beep = false
		return cmccVolumePrompt
	}
	return ""
}

func loadSharedVolume() {
	if rustMixer {
		cmccAudio.cmccAudioState = s1LoadVolume()
		return
	}
	state := cmccAudioState{Percent: cmccStepPercent(4)}
	if data, err := os.ReadFile(configDir + "/audio.json"); err == nil {
		var saved cmccAudioState
		decoded := json.Unmarshal(data, &saved) == nil
		if decoded && saved.Percent > 0 && saved.Percent <= 100 {
			state = saved
			if state.Step < 1 || state.Step > len(cmccGainSteps) {
				// Old settings stored the gain curve position as a percentage.
				bestDistance := 101
				for i, gain := range cmccGainSteps {
					distance := max(gain-state.Percent, state.Percent-gain)
					if distance < bestDistance {
						state.Step, bestDistance = i+1, distance
					}
				}
				state.Percent = cmccStepPercent(state.Step)
			}
		}
	}
	if userEQ.Initial > 0 {
		state.Percent = userEQ.Initial
		state.MediaMuted = false
	}
	state.Step = cmccVolumeStep(state.Percent)
	state.Level = state.audiblePercent()
	if err := cmccApplyVolume(state); err != nil {
		log.Printf("CMCC startup volume: %v", err)
	}
	cmccAudio.cmccAudioState = state
}

func startCMCCAudio() {
	if !rustMixer {
		claimS1Mixer()
	}
	loadSharedVolume()
	state := cmccAudio.cmccAudioState
	if err := cmccApplyMic(state.MicMuted); err != nil {
		if rustMixer {
			cmccAudio.MicMuted = true
			cmccAudio.micPending = true
		}
		log.Printf("CMCC startup microphone: %v", err)
	}
	loadCMCCRing()
	loadCMCCSoundSettings()
	startCMCCPrompts("/usr/share/cmcc-s1/sounds")
	if !cmccRing.bootAt.IsZero() || exists(setupReady) {
		go provisionCMCCAtBoot()
	}
	go listenCMCCVolume()
	go followCMCCAirPlayVolume()
	go followCMCCBluetoothConnections()
	go followCMCCBluetoothVolume()
	if !rustMixer {
		go listenSpeakerKeys()
	}
	go followSpeakerLights()
	go followCMCCReceiverPlayback()
	go listenCMCCArray()
	go listenCMCCHABoard()
	go publishCMCCHABoard()
}

func startCMCCPrompts(directory string) {
	go func() {
		for range cmccPromptReady {
			for name := cmccPrompts.next(); name != ""; name = cmccPrompts.next() {
				if cmccSoundPreferences().promptEnabled(name) {
					playCMCCPromptFile(directory, name)
				}
				if name == cmccStartupPrompt {
					finishCMCCStartupPrompt()
				}
			}
		}
	}()
	if !cmccRing.bootAt.IsZero() && !playCMCCPrompt(cmccStartupPrompt) && model == "CMCC-S1" {
		finishCMCCStartupPrompt()
	}
}

func playCMCCPromptFile(directory, name string) {
	pcm := "cmcc_prompt"
	if name == cmccVolumePrompt && model != miniModel {
		pcm = "cmcc_speaker"
	}
	if model == miniModel {
		setMiniWakePromptPlaying(true)
		defer setMiniWakePromptPlaying(false)
	}
	path := filepath.Join(directory, name+".wav")
	if _, err := command(8, "aplay", "-q", "-D", pcm, "-B", "80000", "-F", "20000", path); err != nil {
		log.Printf("%s prompt %s: %v", model, name, err)
	} else {
		log.Printf("%s prompt played: %s", model, name)
	}
}

func followCMCCBluetoothConnections() {
	ticker := time.NewTicker(700 * time.Millisecond)
	defer ticker.Stop()
	var previous map[string]bool
	for range ticker.C {
		devices, err := pairedPhones()
		if err != nil {
			continue
		}
		connected := make(map[string]bool)
		for _, device := range devices {
			if device["connected"] == true {
				connected[device["address"].(string)] = true
			}
		}
		if previous != nil {
			for address := range connected {
				if !previous[address] {
					playCMCCPrompt("bluetooth_success")
					break
				}
			}
			for address := range previous {
				if !connected[address] {
					playCMCCPrompt("bluetooth_disconnected")
					break
				}
			}
		}
		previous = connected
	}
}

func listenCMCCVolume() {
	const path = "/run/cmcc-media-volume.sock"
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		log.Printf("CMCC media volume socket: %v", err)
		return
	}
	socket, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: path, Net: "unixgram"})
	if err != nil {
		log.Printf("CMCC media volume socket: %v", err)
		return
	}
	defer socket.Close()
	group, err := user.LookupGroup("audio")
	if err == nil {
		var gid int
		gid, err = strconv.Atoi(group.Gid)
		if err == nil {
			err = os.Chown(path, 0, gid)
		}
	}
	if err == nil {
		err = os.Chmod(path, 0660)
	}
	if err != nil {
		log.Printf("CMCC media volume socket permissions: %v", err)
		return
	}
	var keys chan s1Key
	var lastKey, lastVoice, lastTransport uint64
	var credentials []byte
	if rustMixer {
		keys = make(chan s1Key, 8)
		defer close(keys)
		go handleS1Keys(keys)
		credentials, err = enableSatelliteCredentials(socket)
		if err != nil {
			log.Printf("S1 volume sender credentials: %v", err)
			return
		}
	}
	var data [129]byte
	for {
		n, oob, flags, peer, err := socket.ReadMsgUnix(data[:], credentials)
		if err != nil {
			log.Printf("CMCC media volume request: %v", err)
			return
		}
		if rustMixer {
			pid, ok := volumeSender(credentials[:oob], flags)
			if !ok {
				continue
			}
			if n >= 2 && data[0] == 'K' && data[1] == '1' {
				key, valid := decodeKeyFrame(data[:n], s1MonotonicMillis())
				if !valid || !isKeyOwner(pid) {
					continue
				}
				if key.held == 0 {
					suppressSpeakerDirection(cmccKeyDirectionTail)
				} else if key.at > lastKey {
					lastKey = key.at
					select {
					case keys <- key:
					default:
					} // never stall the media socket
				}
				continue
			}
			if n >= 2 && data[0] == 'T' && data[1] == '1' {
				if isSatelliteProcess(pid) {
					action, target, at := s1TransportPacket(data[:n], s1MonotonicMillis(), lastTransport)
					if action != 0 {
						lastTransport = at
						s1HACommand(action, target, at)
					}
				}
				continue
			}
			if n == 11 && data[0] == 'F' && data[1] == '1' && isSatelliteProcess(pid) {
				if reason := s1VoiceFailure(data[2]); reason != "" {
					localVoice.Lock()
					localVoice.action = 0
					localVoice.result = reason
					s1PlaybackHistory.record(volumeOrigin{name: "transport=local-voice result=" + localVoice.result}, 0, 0)
					localVoice.Unlock()
				}
				continue
			}
			if n >= 2 && data[0] == 'V' && data[1] == '1' {
				if isSatelliteProcess(pid) {
					action, at := s1VoicePacket(data[:n], s1MonotonicMillis(), lastVoice)
					if action != 0 {
						lastVoice = at
						queueVoiceAction(action)
					}
				}
				continue
			}
			if n >= 2 && data[0] == 'L' && data[1] == '1' {
				if isSatelliteProcess(pid) {
					if err := s1SatelliteCommand(data[:n]); err != nil {
						// Restore the confirmed board state on a failed command too.
						cmccAudio.Lock()
						sendCMCCHAState(cmccAudio.cmccAudioState)
						cmccAudio.Unlock()
					}
				}
				continue
			}
		}
		if peer == nil || n > 128 {
			continue
		}
		var response []byte
		if err := cmccVolumeCommand(string(data[:n]), peer.Name); err != nil {
			response = []byte(fmt.Sprintf("{\"error\":%q}", err.Error()))
		} else {
			// The hardware acknowledgement is volatile. Keep it out of audio.json
			// and take it under the same lock as the software privacy state.
			cmccAudio.Lock()
			state := struct {
				cmccAudioState
				MicPending bool `json:"micPending,omitempty"`
			}{cmccAudio.cmccAudioState, cmccAudio.micPending}
			cmccAudio.Unlock()
			response, _ = json.Marshal(state)
		}
		socket.WriteToUnix(response, peer)
	}
}

func cmccVolumeCommand(cmd, peer string) error {
	words := strings.Fields(cmd)
	if len(words) == 1 {
		switch words[0] {
		case "state":
			return nil
		case "sync":
			cmccAudio.Lock()
			defer cmccAudio.Unlock()
			sendCMCCHAState(cmccAudio.cmccAudioState)
			return nil
		}
	}
	if len(words) == 3 && words[0] == "volume-scale" && words[2] == "100" {
		words = []string{"volume-percent", words[1]}
	}
	if len(words) != 2 || (words[0] != "volume-percent" && words[0] != "media-mute" && words[0] != "mic") {
		return errors.New("invalid receiver volume command")
	}
	value, err := strconv.Atoi(words[1])
	if err != nil {
		return errors.New("invalid receiver volume value")
	}
	if words[0] == "mic" && value != 0 && value != 1 {
		return errors.New("invalid microphone setting")
	}
	return changeCMCCAudio(words[0], value, nil, socketVolumeOrigin(peer))
}

func cmccAudioClient(args []string) error {
	action := ""
	switch {
	case len(args) == 1 && args[0] == "sync":
		action = "sync"
	case len(args) == 2 && args[0] == "set":
		action = "volume-percent " + args[1]
	case len(args) == 2 && args[0] == "mic":
		action = "mic " + args[1]
	default:
		return errors.New("usage: tr-volume set <0–100>, tr-volume mic <0|1>, or tr-volume sync")
	}
	if model == "CMCC-SL1" {
		if action == "sync" {
			action = "state"
		}
		reply, err := panel(action)
		if err != nil {
			return err
		}
		var state struct{ SliderPercent, Percent int }
		if err := json.Unmarshal(reply, &state); err != nil {
			return err
		}
		sendCMCCHAState(cmccAudioState{Level: state.SliderPercent, Percent: state.Percent})
		return nil
	}
	temp, err := os.MkdirTemp("/run", "cmcc-volume-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(temp)
	conn, err := net.DialUnix("unixgram", &net.UnixAddr{Name: filepath.Join(temp, "reply"), Net: "unixgram"},
		&net.UnixAddr{Name: "/run/cmcc-media-volume.sock", Net: "unixgram"})
	if err != nil {
		return err
	}
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
		return err
	}
	if _, err := conn.Write([]byte(action)); err != nil {
		return err
	}
	var reply [512]byte
	n, err := conn.Read(reply[:])
	if err != nil {
		return err
	}
	var status struct {
		Error string
	}
	if err := json.Unmarshal(reply[:n], &status); err != nil {
		return err
	}
	if status.Error != "" {
		return errors.New(status.Error)
	}
	return nil
}

func sendCMCCHAState(state cmccAudioState) {
	cmccNotify("CMCC_VOLUME_STATE:" + strconv.Itoa(state.Level) + "," + strconv.Itoa(state.Percent))
}

func cmccNotify(message string) {
	conn, err := net.DialUnix("unixgram", nil, &net.UnixAddr{Name: "/tmp/lva-control.sock", Net: "unixgram"})
	if err != nil {
		return
	}
	defer conn.Close()
	_ = conn.SetWriteDeadline(time.Now().Add(50 * time.Millisecond))
	_, _ = conn.Write([]byte(message))
}
