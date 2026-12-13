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

type s1AudioState struct {
	Level      int  `json:"level"`
	Percent    int  `json:"percent"`
	Step       int  `json:"step"`
	MediaMuted bool `json:"mediaMuted"`
	MicMuted   bool `json:"micMuted"`
}

var s1Audio struct {
	sync.Mutex
	s1AudioState
	revision uint64
	save     *time.Timer
}

// Preserve the speaker's gain curve while exposing 12 evenly spaced steps
// to receivers and sliders.
var s1GainSteps = [...]int{25, 33, 40, 48, 60, 69, 74, 80, 86, 92, 94, 100}

func s1VolumeStep(percent int) int {
	if percent == 0 {
		return 0
	}
	return max(1, (percent*len(s1GainSteps)+50)/100)
}

func s1StepPercent(step int) int {
	return (step*100 + len(s1GainSteps)/2) / len(s1GainSteps)
}

func (s s1AudioState) audibleStep() int {
	if s.MediaMuted {
		return 0
	}
	return s.Step
}

const (
	s1StartupPrompt = "startup_ring"
	s1VolumePrompt  = "adjust_volume"
	s1WakePrompt    = "wakeup_response_1"
)

type s1PromptQueue struct {
	sync.Mutex
	voice []string
	beep  bool
}

var s1Prompts s1PromptQueue
var s1PromptReady = make(chan struct{}, 1)

func s1Snapshot() (s1AudioState, uint64) {
	s1Audio.Lock()
	defer s1Audio.Unlock()
	return s1Audio.s1AudioState, s1Audio.revision
}

func (s s1AudioState) audiblePercent() int {
	if s.MediaMuted {
		return 0
	}
	return s.Percent
}

func s1VolumeMixer(percent int) int {
	if percent == 0 {
		return 0
	}
	// Interpolate between the existing hardware-key gain points.
	lowerPercent, lowerGain := 0, 0.
	for i, gain := range s1GainSteps {
		upperPercent := s1StepPercent(i + 1)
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

func s1KeyVolume(percent, direction int) int {
	step := s1VolumeStep(percent)
	boundary := s1StepPercent(step)
	if direction > 0 && boundary <= percent || direction < 0 && boundary >= percent {
		step += direction
	}
	return s1StepPercent(min(len(s1GainSteps), max(0, step)))
}

func s1ApplyVolume(s s1AudioState) error {
	device := "hw:CMCCS1"
	if model == "MINI-S1" {
		device = "hw:0"
	}
	_, err := command(2, "amixer", "-q", "-D", device, "cset",
		"name=CMCC Media Playback Volume", strconv.Itoa(s1VolumeMixer(s.audiblePercent())))
	return err
}

func s1ApplyMic(muted bool) error {
	if model == "MINI-S1" {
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
	const marker = "/run/sl1-mic-muted"
	if muted {
		return os.WriteFile(marker, nil, 0600)
	}
	if err := os.Remove(marker); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// Commit both changes and their revision under the same lock for keys and receivers.
func changeS1Audio(action string, value int, expectedRevision *uint64) error {
	s1Audio.Lock()
	defer s1Audio.Unlock()
	if expectedRevision != nil && *expectedRevision != s1Audio.revision {
		return errors.New("volume changed concurrently")
	}
	state := s1Audio.s1AudioState
	switch action {
	case "volume":
		if value < 0 || value >= len(s1GainSteps) {
			return errors.New("invalid volume step")
		}
		value = s1StepPercent(value + 1)
		fallthrough
	case "volume-percent":
		if value < 0 || value > 100 {
			return errors.New("volume must be 0–100")
		}
	case "volume-step":
		value = s1KeyVolume(state.audiblePercent(), value)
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
			state.Step = s1VolumeStep(value)
		}
	}
	state.Level = state.audiblePercent()
	if state == s1Audio.s1AudioState {
		if action != "mic" {
			sendS1HAState(state)
		}
		if action == "volume-step" {
			showS1VolumeRing(state.audibleStep())
			if model == "MINI-S1" {
				playS1Prompt(s1VolumePrompt)
			}
		}
		return nil
	}
	if action == "mic" {
		if err := s1ApplyMic(state.MicMuted); err != nil {
			return err
		}
		if state.MicMuted {
			playS1Prompt("go_to_sleep_hand_1")
		} else {
			playS1Prompt("cancel_sleep")
		}
	} else {
		if err := s1ApplyVolume(state); err != nil {
			return err
		}
		s1Audio.revision++
		sendS1HAState(state)
		showS1VolumeRing(state.audibleStep())
		if action == "volume-step" {
			playS1Prompt(s1VolumePrompt)
		}
	}
	s1Audio.s1AudioState = state
	if s1Audio.save != nil {
		s1Audio.save.Stop()
	}
	s1Audio.save = time.AfterFunc(600*time.Millisecond, func() {
		s1Audio.Lock()
		defer s1Audio.Unlock()
		data, _ := json.Marshal(s1Audio.s1AudioState)
		if err := saveSetting("audio.json", data); err != nil {
			log.Printf("S1 audio settings: %v", err)
		}
	})
	return nil
}

func (s s1SoundSettings) promptEnabled(name string) bool {
	switch name {
	case s1StartupPrompt:
		return s.Startup
	case s1WakePrompt:
		return s.Wake
	default:
		return s.Operation
	}
}

func playS1Prompt(name string) bool {
	if (model != "CMCC-S1" && model != "MINI-S1") || !s1SoundPreferences().promptEnabled(name) {
		return false
	}
	s1Prompts.enqueue(name)
	select {
	case s1PromptReady <- struct{}{}:
	default:
	}
	return true
}

func (q *s1PromptQueue) enqueue(name string) {
	q.Lock()
	defer q.Unlock()
	if name == s1VolumePrompt {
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

func (q *s1PromptQueue) next() string {
	q.Lock()
	defer q.Unlock()
	if len(q.voice) != 0 {
		name := q.voice[0]
		q.voice = slices.Delete(q.voice, 0, 1)
		return name
	}
	if q.beep {
		q.beep = false
		return s1VolumePrompt
	}
	return ""
}

func loadSharedVolume() {
	state := s1AudioState{Percent: s1StepPercent(4)}
	if data, err := os.ReadFile(configDir + "/audio.json"); err == nil {
		var saved s1AudioState
		if json.Unmarshal(data, &saved) == nil && saved.Percent > 0 && saved.Percent <= 100 {
			state = saved
			if state.Step < 1 || state.Step > len(s1GainSteps) {
				// Old settings stored the gain curve position as a percentage.
				bestDistance := 101
				for i, gain := range s1GainSteps {
					distance := max(gain-state.Percent, state.Percent-gain)
					if distance < bestDistance {
						state.Step, bestDistance = i+1, distance
					}
				}
				state.Percent = s1StepPercent(state.Step)
			}
		}
	}
	state.Step = s1VolumeStep(state.Percent)
	state.Level = state.audiblePercent()
	if err := s1ApplyVolume(state); err != nil {
		log.Printf("S1 startup volume: %v", err)
	}
	s1Audio.s1AudioState = state
}

func startS1Audio() {
	loadSharedVolume()
	state := s1Audio.s1AudioState
	if err := s1ApplyMic(state.MicMuted); err != nil {
		log.Printf("S1 startup microphone: %v", err)
	}
	loadS1Ring()
	loadS1SoundSettings()
	startS1Prompts("/usr/share/cmcc-s1/sounds")
	if !s1Ring.bootAt.IsZero() || exists(setupReady) {
		go provisionS1AtBoot()
	}
	go listenS1Volume()
	go followS1AirPlayVolume()
	go followS1BluetoothConnections()
	go followS1BluetoothVolume()
	go listenSpeakerKeys()
	go followSpeakerLights()
	go followS1ReceiverPlayback()
	go listenS1Array()
	go listenS1HABoard()
	go publishS1HABoard()
}

func startS1Prompts(directory string) {
	go func() {
		for range s1PromptReady {
			for name := s1Prompts.next(); name != ""; name = s1Prompts.next() {
				if s1SoundPreferences().promptEnabled(name) {
					playS1PromptFile(directory, name)
				}
				if name == s1StartupPrompt {
					finishS1StartupPrompt()
				}
			}
		}
	}()
	if !s1Ring.bootAt.IsZero() && !playS1Prompt(s1StartupPrompt) && model == "CMCC-S1" {
		finishS1StartupPrompt()
	}
}

func playS1PromptFile(directory, name string) {
	pcm := "cmcc_prompt"
	if name == s1VolumePrompt && model != "MINI-S1" {
		pcm = "cmcc_speaker"
	}
	if model == "MINI-S1" {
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

func followS1BluetoothConnections() {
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
					playS1Prompt("bluetooth_success")
					break
				}
			}
			for address := range previous {
				if !connected[address] {
					playS1Prompt("bluetooth_disconnected")
					break
				}
			}
		}
		previous = connected
	}
}

func listenS1Volume() {
	const path = "/run/sl1-media-volume.sock"
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		log.Printf("S1 media volume socket: %v", err)
		return
	}
	socket, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: path, Net: "unixgram"})
	if err != nil {
		log.Printf("S1 media volume socket: %v", err)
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
		log.Printf("S1 media volume socket permissions: %v", err)
		return
	}
	var data [128]byte
	for {
		n, peer, err := socket.ReadFromUnix(data[:])
		if err != nil {
			log.Printf("S1 media volume request: %v", err)
			return
		}
		if peer == nil {
			continue
		}
		var response []byte
		if err := s1VolumeCommand(string(data[:n])); err != nil {
			response = []byte(fmt.Sprintf("{\"error\":%q}", err.Error()))
		} else {
			state, _ := s1Snapshot()
			response, _ = json.Marshal(state)
		}
		socket.WriteToUnix(response, peer)
	}
}

func s1VolumeCommand(cmd string) error {
	words := strings.Fields(cmd)
	if len(words) == 1 {
		switch words[0] {
		case "state":
			return nil
		case "sync":
			s1Audio.Lock()
			defer s1Audio.Unlock()
			sendS1HAState(s1Audio.s1AudioState)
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
	return changeS1Audio(words[0], value, nil)
}

func s1AudioClient(args []string) error {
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
		sendS1HAState(s1AudioState{Level: state.SliderPercent, Percent: state.Percent})
		return nil
	}
	temp, err := os.MkdirTemp("/run", "cmcc-volume-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(temp)
	conn, err := net.DialUnix("unixgram", &net.UnixAddr{Name: filepath.Join(temp, "reply"), Net: "unixgram"},
		&net.UnixAddr{Name: "/run/sl1-media-volume.sock", Net: "unixgram"})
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

func sendS1HAState(state s1AudioState) {
	conn, err := net.DialUnix("unixgram", nil, &net.UnixAddr{Name: "/tmp/lva-control.sock", Net: "unixgram"})
	if err != nil {
		return
	}
	defer conn.Close()
	_ = conn.SetWriteDeadline(time.Now().Add(50 * time.Millisecond))
	_, _ = conn.Write([]byte("CMCC_VOLUME_STATE:" + strconv.Itoa(state.Level) + "," + strconv.Itoa(state.Percent)))
}
