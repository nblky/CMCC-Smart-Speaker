// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net"
	"os"
	"sync"
	"time"

	"cmcc-sl1/webui/internal/acoustics"
)

const (
	s1ArraySocket   = "/run/cmcc-ha-data/array.sock"
	s1ArrayChannels = 10
	s1ArrayPeriod   = 160
	s1DirectionSize = 4 * s1ArrayPeriod * 4
	s1DirectionAge  = 1100 * time.Millisecond
)

type s1AcousticProfile struct {
	Orientation [4]int                 `json:"orientation"`
	Room        *acoustics.RoomProfile `json:"room,omitempty"`
}

var s1Array struct {
	sync.Mutex
	profile    s1AcousticProfile
	record     chan []int16
	last       time.Time
	micPower   [4]float64
	music      acoustics.PlaybackMeter
	musicAt    time.Time
	directions s1DirectionHistory
}

type s1DirectionFrame struct {
	at    time.Time
	power float64
	angle float64
	valid bool
}

// Keep more than 1.1 seconds of 40 ms estimates without allocating on capture.
type s1DirectionHistory struct {
	frames [32]s1DirectionFrame
	next   int
}

func (h *s1DirectionHistory) add(frame s1DirectionFrame) {
	h.frames[h.next] = frame
	h.next = (h.next + 1) % len(h.frames)
}

func (h *s1DirectionHistory) direction(now time.Time) (float64, bool) {
	var peak float64
	for _, frame := range h.frames {
		if now.Sub(frame.at) < s1DirectionAge {
			peak = max(peak, frame.power)
		}
	}
	var voiced [32]s1DirectionFrame
	count := 0
	var total float64
	for _, frame := range h.frames {
		// Exclude estimates from quiet tails and background noise relative to
		// the strongest part of the utterance, even if that frame had no angle.
		if frame.valid && now.Sub(frame.at) < s1DirectionAge && frame.power >= peak/8 {
			voiced[count] = frame
			count++
			total += frame.power
		}
	}

	const radius = 30
	var bestPower, bestAngle float64
	for _, center := range voiced[:count] {
		var power, offset float64
		var support int
		for _, frame := range voiced[:count] {
			delta := math.Remainder(frame.angle-center.angle, 360)
			if math.Abs(delta) <= radius {
				power += frame.power
				offset += delta * frame.power
				support++
			}
		}
		if support >= 3 && power > bestPower {
			bestPower, bestAngle = power, center.angle+offset/power
		}
	}
	if bestPower <= total/2 {
		return 0, false
	}
	return math.Mod(bestAngle+360, 360), true
}

func listenS1Array() {
	if err := os.MkdirAll("/run/cmcc-ha-data", 0755); err != nil {
		return
	}
	_ = os.Remove(s1ArraySocket)
	socket, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: s1ArraySocket, Net: "unixgram"})
	if err != nil {
		fmt.Fprintf(os.Stderr, "CMCC-S1 acoustic input: %v\n", err)
		return
	}
	defer socket.Close()
	if err := os.Chmod(s1ArraySocket, 0600); err != nil {
		return
	}
	s1Array.Lock()
	s1Array.profile.Orientation = [4]int{-1, -1, -1, -1}
	if data, err := os.ReadFile(configDir + "/acoustics.json"); err == nil {
		_ = json.Unmarshal(data, &s1Array.profile)
	}
	s1Array.Unlock()
	frame := make([]byte, s1ArrayPeriod*s1ArrayChannels*2)
	samples := make([]int16, len(frame)/2)
	positions := [4][2]float64{{0, .035}, {.035, 0}, {0, -.035}, {-.035, 0}}
	analysis := make([]int16, 0, s1DirectionSize)
	var filtered [s1DirectionSize]int16
	analysisOrder := [4]int{-1, -1, -1, -1}
	var analysisPower float64
	var audioPresent bool
	var playback [acoustics.PlaybackFrames][2]int16
	var playbackCount int
	for {
		n, err := socket.Read(frame)
		if err != nil {
			return
		}
		if n != len(frame) {
			continue
		}
		for i := range samples {
			samples[i] = int16(binary.LittleEndian.Uint16(frame[2*i:]))
		}
		now := time.Now()
		var framePower [4]float64
		for row := 0; row < len(samples); row += s1ArrayChannels {
			for channel := range framePower {
				sample := float64(samples[row+channel]) / 32768
				framePower[channel] += sample * sample
			}
		}
		s1Array.Lock()
		gap := now.Sub(s1Array.last) > 120*time.Millisecond
		order := s1Array.profile.Orientation
		if gap || order != analysisOrder {
			analysis = analysis[:0]
			analysisOrder = order
			analysisPower = 0
			audioPresent = false
			s1Array.directions = s1DirectionHistory{}
		}
		if gap {
			playbackCount = 0
		}
		for channel, sum := range framePower {
			power := sum / s1ArrayPeriod
			if gap {
				s1Array.micPower[channel] = power
			} else {
				// Smooth the 10 ms windows over roughly 250 ms for the Web meter.
				s1Array.micPower[channel] += 0.04 * (power - s1Array.micPower[channel])
			}
		}
		s1Array.last = now
		recorder := s1Array.record
		s1Array.Unlock()
		if recorder != nil {
			select {
			case recorder <- append([]int16(nil), samples...):
			default:
			}
		}
		orientationReady := validS1Orientation(order)
		if orientationReady {
			for _, sum := range framePower {
				analysisPower += sum
			}
		}

		analyzeMusic := s1AnalyzeMusic.Load()
		if !analyzeMusic {
			playbackCount = 0
		}
		for row := 0; row < len(samples); row += s1ArrayChannels {
			if analyzeMusic {
				playback[playbackCount] = [2]int16{samples[row+8], samples[row+9]}
				playbackCount++
				if playbackCount == len(playback) {
					meter := acoustics.MeasurePlayback(&playback)
					s1Array.Lock()
					s1Array.music, s1Array.musicAt = meter, now
					s1Array.Unlock()
					playbackCount = 0
				}
			}
			audioPresent = audioPresent ||
				math.Abs(float64(samples[row+8])) > 32 || math.Abs(float64(samples[row+9])) > 32
			if orientationReady {
				for _, channel := range order {
					analysis = append(analysis, samples[row+channel])
				}
			}
		}
		if len(analysis) < cap(analysis) {
			continue
		}
		if !audioPresent {
			// Smooth each microphone independently. High-frequency phase
			// differences can skew the delay estimate by a fraction of a sample.
			for i := 8; i < len(analysis)-8; i++ {
				sum := int(analysis[i-8]) + 4*int(analysis[i-4]) + 6*int(analysis[i]) +
					4*int(analysis[i+4]) + int(analysis[i+8])
				filtered[i] = int16(sum / 16)
			}
			angle, ok := acoustics.Direction(filtered[8:len(analysis)-8], 4, positions[:])
			s1Array.Lock()
			if order == s1Array.profile.Orientation {
				s1Array.directions.add(s1DirectionFrame{at: now, power: analysisPower, angle: angle, valid: ok})
			}
			s1Array.Unlock()
		}
		analysis = analysis[:0]
		analysisPower = 0
		audioPresent = false
	}
}

func s1IdleOrMusicLights(now time.Time, prefs s1RingSettings, playing, mediaMuted bool) [s1RingLEDs][3]int {
	if !playing {
		if prefs.Standby {
			return s1VoiceLights(prefs.Idle, nil)
		}
		return [s1RingLEDs][3]int{}
	}
	if !prefs.Visualizer || mediaMuted {
		return [s1RingLEDs][3]int{}
	}
	s1Array.Lock()
	meter, at := s1Array.music, s1Array.musicAt
	s1Array.Unlock()
	if now.Sub(at) >= 250*time.Millisecond || meter.Power < 1e-7 {
		return [s1RingLEDs][3]int{}
	}
	var lights [s1RingLEDs][3]int
	if prefs.Style == "spectrum" {
		palette := [7][3]int{{96, 0, 0}, {96, 26, 0}, {80, 72, 0}, {0, 80, 8}, {0, 65, 85}, {0, 15, 96}, {68, 0, 90}}
		for band, power := range meter.Bands {
			strength := s1MusicStrength(power)
			for channel, value := range palette[band] {
				lights[band][channel] = int(math.Round(float64(value) * strength))
			}
		}
	} else {
		count := max(1, int(math.Ceil(s1MusicStrength(meter.Power)*s1RingLEDs)))
		for pos := 0; pos < count; pos++ {
			red := 80 * pos / (s1RingLEDs - 1)
			lights[pos] = [3]int{red, 80 - red, 0}
		}
	}
	return s1RingLightsByPWM(lights)
}

func s1MusicStrength(power float64) float64 {
	return min(1, max(0, (10*math.Log10(max(power, 1e-10))+65)/45))
}

func validS1Orientation(order [4]int) bool {
	var seen uint8
	for _, channel := range order {
		if channel < 0 || channel >= 4 || seen&(1<<channel) != 0 {
			return false
		}
		seen |= 1 << channel
	}
	return true
}

func s1CaptureAcoustics(seconds int, during func() error) ([]int16, error) {
	audio, _ := s1Snapshot()
	if audio.MicMuted || s1VoicePhase() != "idle" {
		return nil, errors.New("voice service must be idle with microphones enabled")
	}
	s1Array.Lock()
	if s1Array.record != nil || time.Since(s1Array.last) > time.Second {
		s1Array.Unlock()
		return nil, errors.New("microphone array unavailable or measurement already running")
	}
	queue := make(chan []int16, 128)
	s1Array.record = queue
	s1Array.Unlock()
	defer func() {
		s1Array.Lock()
		s1Array.record = nil
		s1Array.Unlock()
	}()
	var played <-chan error
	if during != nil {
		done := make(chan error, 1)
		played = done
		go func() {
			time.Sleep(300 * time.Millisecond)
			done <- during()
		}()
	}
	deadline := time.NewTimer(time.Duration(seconds+1) * time.Second)
	defer deadline.Stop()
	total := seconds * acoustics.Rate * s1ArrayChannels
	samples := make([]int16, 0, total)
	for len(samples) < total || played != nil {
		select {
		case frame := <-queue:
			if len(samples) < total {
				samples = append(samples, frame...)
			}
		case err := <-played:
			if err != nil {
				return nil, err
			}
			played = nil
		case <-deadline.C:
			return nil, errors.New("microphone stream stopped during measurement")
		}
	}
	return samples, nil
}

func saveS1Acoustics(profile s1AcousticProfile) error {
	data, err := json.Marshal(profile)
	if err != nil {
		return err
	}
	if err := saveSetting("acoustics.json", data); err != nil {
		return err
	}
	s1Array.profile = profile
	s1Array.directions = s1DirectionHistory{}
	return nil
}

func calibrateS1Room() error {
	for _, receiver := range mediaStatus() {
		if receiver.State == "playing" {
			return errors.New("pause music before measuring room acoustics")
		}
	}
	f, err := os.CreateTemp("/run/cmcc-ha-data", "sweep-*.pcm")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	sweep := acoustics.Sweep()
	err = binary.Write(f, binary.LittleEndian, sweep)
	closeErr := f.Close()
	if err := errors.Join(err, closeErr); err != nil {
		return err
	}
	capture, err := s1CaptureAcoustics(3, func() error {
		_, err := command(5, "aplay", "-q", "-t", "raw", "-f", "S16_LE", "-c", "1", "-r", "16000", "-D", "cmcc_speaker", f.Name())
		return err
	})
	if err != nil {
		return err
	}
	frames := len(capture) / s1ArrayChannels
	mic, ref := make([]int16, frames), make([]int16, frames)
	for i := range mic {
		row := i * s1ArrayChannels
		mic[i] = capture[row]
		ref[i] = int16((int(capture[row+8]) + int(capture[row+9])) / 2)
	}
	room, err := acoustics.MeasureRoom(mic, ref)
	if err != nil {
		return err
	}
	s1Array.Lock()
	defer s1Array.Unlock()
	profile := s1Array.profile
	profile.Room = &room
	return saveS1Acoustics(profile)
}

func calibrateS1Orientation(position int) error {
	if position < 0 || position >= 4 {
		return errors.New("invalid position")
	}
	capture, err := s1CaptureAcoustics(2, nil)
	if err != nil {
		return err
	}
	strongest, ok := acoustics.NearMicrophone(capture, s1ArrayChannels, 4)
	if !ok {
		return errors.New("orientation signal unclear")
	}
	s1Array.Lock()
	defer s1Array.Unlock()
	profile := s1Array.profile
	for i, channel := range profile.Orientation {
		if i != position && channel == strongest {
			return errors.New("microphone already mapped to another position")
		}
	}
	profile.Orientation[position] = strongest
	return saveS1Acoustics(profile)
}
