// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"os"
	"slices"
	"sync"
	"time"

	"cmcc-speaker/webui/internal/acoustics"
)

const (
	cmccArraySocket   = "/run/cmcc-ha-data/array.sock"
	arrayGeometryFile = "cmcc-mic-geometry.json"

	cmccArrayPeriod = 160

	cmccDirectionAge          = 1100 * time.Millisecond
	cmccDirectionPlaybackTail = 180 * time.Millisecond
)

// SL1 measures its front/right baselines on the installed six-channel array.
func arrayStride() int {
	if model == miniModel {
		return 6
	}
	if model == "CMCC-SL1" {
		return 8
	}
	return 10
}
func arrayMicCount() int {
	if model == "CMCC-SL1" {
		return 6
	}
	return 4
}

var measurementMu sync.Mutex

type cmccAcousticProfile struct {
	RoomRounds  int                    `json:"roomRounds,omitempty"`
	Bearings    *[8][]float64          `json:"bearings,omitempty"`
	Axes        [2][]float64           `json:"axes,omitempty"`
	Orientation [4]int                 `json:"orientation"`
	Room        *acoustics.RoomProfile `json:"room,omitempty"`
}

var cmccArray struct {
	sync.Mutex
	profile        cmccAcousticProfile
	record         chan []int16
	roomRound      int
	last           time.Time
	wakeMeter      *cmccWakeMeter
	referenceReady bool
	micPower       [6]float64
	music          acoustics.PlaybackMeter
	musicAt        time.Time
	directions     cmccDirectionHistory
}

type cmccDirectionFrame struct {
	at         time.Time
	power      float64
	angle      float64
	confidence float64
	valid      bool
}

// Keep more than 1.1 seconds of 40 ms estimates without allocating on capture.
type cmccDirectionHistory struct {
	frames       [32]cmccDirectionFrame
	next         int
	blockedUntil time.Time
	beforeChime  cmccDirectionFrame
}

func (h *cmccDirectionHistory) clear() {
	clear(h.frames[:])
	h.next = 0
	h.beforeChime = cmccDirectionFrame{}
}

// The S1 wake chime can reach the reference input before the 50 ms light
// poll sees "listening". Keep only a consensus across that edge, never mix
// raw and echo-cancelled frames or use the old bearing for the idle preview.
func (h *cmccDirectionHistory) startS1Playback(now time.Time) {
	angle, confidence, ok := h.estimate(now)
	h.clear()
	h.beforeChime = cmccDirectionFrame{at: now, angle: angle, confidence: confidence, valid: ok}
}

func (h *cmccDirectionHistory) listeningDirection(now time.Time) (float64, bool) {
	angle, _, ok := h.listeningEstimate(now)
	return angle, ok
}

func (h *cmccDirectionHistory) listeningEstimate(now time.Time) (float64, float64, bool) {
	if frame := h.beforeChime; frame.valid && now.Sub(frame.at) < 120*time.Millisecond {
		return frame.angle, frame.confidence, true
	}
	return h.estimate(now)
}

func (h *cmccDirectionHistory) suppressUntil(until time.Time) {
	if until.After(h.blockedUntil) {
		h.clear()
		h.blockedUntil = until
	}
}

func suppressSpeakerDirection(duration time.Duration) {
	cmccArray.Lock()
	cmccArray.directions.suppressUntil(time.Now().Add(duration))
	cmccArray.Unlock()
}

func (h *cmccDirectionHistory) add(frame cmccDirectionFrame) {
	if frame.at.Before(h.blockedUntil) {
		return
	}
	h.frames[h.next] = frame
	h.next = (h.next + 1) % len(h.frames)
}

func (h *cmccDirectionHistory) direction(now time.Time) (float64, bool) {
	angle, _, ok := h.estimate(now)
	return angle, ok
}

func (h *cmccDirectionHistory) estimate(now time.Time) (float64, float64, bool) {
	if now.Before(h.blockedUntil) {
		return 0, 0, false
	}
	var peak float64
	for _, frame := range h.frames {
		if now.Sub(frame.at) < cmccDirectionAge {
			peak = max(peak, frame.power)
		}
	}
	var voiced [32]cmccDirectionFrame
	count := 0
	var total float64
	for _, frame := range h.frames {
		// Exclude estimates from quiet tails and background noise relative to
		// the strongest part of the utterance, even if that frame had no angle.
		if frame.valid && now.Sub(frame.at) < cmccDirectionAge && frame.power >= peak/8 {
			voiced[count] = frame
			count++
			total += frame.power
		}
	}

	const radius = 30
	var bestPower, bestAngle, bestConfidence float64
	for _, center := range voiced[:count] {
		var power, offset, confidence float64
		var support int
		for _, frame := range voiced[:count] {
			delta := math.Remainder(frame.angle-center.angle, 360)
			if math.Abs(delta) <= radius {
				power += frame.power
				confidence += frame.confidence * frame.power
				offset += delta * frame.power
				support++
			}
		}
		if support >= 3 && power > bestPower {
			bestPower, bestAngle = power, center.angle+offset/power
			bestConfidence = confidence
		}
	}
	if bestPower <= total/2 {
		return 0, 0, false
	}
	return math.Mod(bestAngle+360, 360), min(1, bestConfidence/total), true
}

// Physical coordinates in the order used by S1's position calibration.
var cmccMicPositions = [4][2]float64{{0, .035}, {.035, 0}, {0, -.035}, {-.035, 0}}

func publishArrayGeometry(profile cmccAcousticProfile) {
	var positions [][2]float64
	if model == "CMCC-SL1" {
		if axes, ready := sl1Geometry(profile.Axes); ready {
			positions = axes[:]
		}
	} else if validCMCCOrientation(profile.Orientation) {
		ordered := [4][2]float64{}
		for side, channel := range profile.Orientation {
			ordered[channel] = cmccMicPositions[side]
		}
		positions = ordered[:]
	}
	data, _ := json.Marshal(positions)
	if err := saveSettingAt("/run", arrayGeometryFile, data); err != nil {
		fmt.Fprintln(os.Stderr, "voice array geometry:", err)
	}
}

func listenCMCCArray() {
	if err := os.MkdirAll("/run/cmcc-ha-data", 0755); err != nil {
		return
	}
	_ = os.Remove(cmccArraySocket)
	socket, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: cmccArraySocket, Net: "unixgram"})
	if err != nil {
		fmt.Fprintf(os.Stderr, "CMCC-S1 acoustic input: %v\n", err)
		return
	}
	defer socket.Close()
	if err := os.Chmod(cmccArraySocket, 0600); err != nil {
		return
	}
	cmccArray.Lock()
	cmccArray.profile.Orientation = [4]int{-1, -1, -1, -1}
	if data, err := os.ReadFile(configDir + "/acoustics.json"); err == nil {
		_ = json.Unmarshal(data, &cmccArray.profile)
	}
	publishArrayGeometry(cmccArray.profile)
	publishS1Echo(cmccArray.profile)
	cmccArray.Unlock()
	stride, mics := arrayStride(), arrayMicCount()
	ref := stride - 2
	frame := make([]byte, cmccArrayPeriod*stride*2)
	samples := make([]int16, len(frame)/2)
	positions := cmccMicPositions[:]
	analysis := make([]int16, 0, 4*cmccArrayPeriod*mics)
	filtered := make([]int16, cap(analysis))
	var lastAxes [6][2]float64
	analysisOrder := [4]int{-1, -1, -1, -1}
	var analysisPower float64
	var playbackUntil time.Time
	var wasPlaying bool
	var echo acoustics.PlaybackEcho
	var appliedRoom *acoustics.RoomProfile
	var residual [cmccArrayPeriod * 4]int16
	var playback [acoustics.PlaybackFrames][2]int16
	var playbackCount int
	for {
		n, err := socket.Read(frame)
		if err != nil {
			return
		}
		hasRef := n == len(frame)
		if hasRef {
			for i := range samples {
				samples[i] = int16(binary.LittleEndian.Uint16(frame[2*i:]))
			}
		} else if model == miniModel && n == cmccArrayPeriod*mics*2 {
			for i := 0; i < cmccArrayPeriod; i++ {
				for ch := 0; ch < mics; ch++ {
					samples[i*stride+ch] = int16(binary.LittleEndian.Uint16(frame[2*(i*mics+ch):]))
				}
				samples[i*stride+ref], samples[i*stride+ref+1] = 0, 0
			}
		} else {
			if model == "CMCC-S1" {
				if meter := decodeCMCCWakeMeter(frame[:n], time.Now()); meter != nil {
					cmccArray.Lock()
					cmccArray.wakeMeter = meter
					cmccArray.Unlock()
				}
			}
			continue
		}
		now := time.Now()
		var powers [6]float64
		var referenceSum, referenceSquares [2]int64
		framePower := powers[:mics]
		for row := 0; row < len(samples); row += stride {
			for channel := range framePower {
				sample := float64(samples[row+channel]) / 32768
				framePower[channel] += sample * sample
			}
			for channel := range referenceSum {
				sample := int64(samples[row+ref+channel])
				referenceSum[channel] += sample
				referenceSquares[channel] += sample * sample
			}
		}
		for channel, sum := range referenceSum {
			// The SL1 analog playback ADC has a nonzero floor. Detect AC
			// energy in each lane independently to preserve stereo cues.
			const threshold = 40 * cmccArrayPeriod
			if cmccArrayPeriod*referenceSquares[channel]-sum*sum > threshold*threshold {
				playbackUntil = now.Add(cmccDirectionPlaybackTail)
			}
		}
		cmccArray.Lock()
		playing := now.Before(playbackUntil)
		directionBlocked := now.Before(cmccArray.directions.blockedUntil)
		gap := now.Sub(cmccArray.last) > 120*time.Millisecond
		order := cmccArray.profile.Orientation
		channels := order[:]
		geometry := positions
		orientationReady := validCMCCOrientation(order)
		var axes [6][2]float64
		if model == "CMCC-SL1" {
			channels = []int{0, 1, 2, 3, 4, 5}
			axes, orientationReady = sl1Geometry(cmccArray.profile.Axes)
			geometry = axes[:]
		}
		reset := gap || order != analysisOrder || axes != lastAxes
		if reset || playing != wasPlaying {
			lastAxes = axes
			analysisOrder = order
			if !reset && playing && model == "CMCC-S1" {
				cmccArray.directions.startS1Playback(now)
			} else {
				cmccArray.directions.clear()
			}
			analysis = analysis[:0]
			analysisPower = 0
		}
		wasPlaying = playing
		if gap {
			cmccArray.wakeMeter = nil
			playbackCount = 0
		}
		var room *acoustics.RoomProfile
		if model == "CMCC-S1" && cmccArray.profile.RoomRounds == 3 {
			room = cmccArray.profile.Room
		}
		if gap || appliedRoom != room {
			appliedRoom = room
			echo.Configure(room)
			analysis = analysis[:0]
			analysisPower = 0
		}
		for channel, sum := range framePower {
			power := sum / cmccArrayPeriod
			if gap {
				cmccArray.micPower[channel] = power
			} else {
				// Smooth the 10 ms windows over roughly 250 ms for the Web meter.
				cmccArray.micPower[channel] += 0.04 * (power - cmccArray.micPower[channel])
			}
		}
		cmccArray.referenceReady = hasRef
		cmccArray.last = now
		recorder := cmccArray.record
		cmccArray.Unlock()
		if recorder != nil {
			select {
			case recorder <- append([]int16(nil), samples...):
			default:
			}
		}
		locate := orientationReady && !directionBlocked
		directionPCM, directionStride := samples, stride
		if playing {
			// SL1 continues to suppress localization during local playback.
			if model == "CMCC-S1" && orientationReady {
				voice := echo.Cancel(samples, residual[:])
				locate = locate && voice
				directionPCM, directionStride = residual[:], mics
			} else {
				locate = false
			}
		}
		if !locate {
			analysis = analysis[:0]
			analysisPower = 0
		}

		analyzeMusic := cmccAnalyzeMusic.Load()
		if !analyzeMusic {
			playbackCount = 0
		}
		for row := 0; row < len(samples); row += stride {
			if analyzeMusic {
				playback[playbackCount] = [2]int16{samples[row+ref], samples[row+ref+1]}
				playbackCount++
				if playbackCount == len(playback) {
					meter := acoustics.MeasurePlayback(&playback)
					cmccArray.Lock()
					cmccArray.music, cmccArray.musicAt = meter, now
					cmccArray.Unlock()
					playbackCount = 0
				}
			}
			if locate {
				for _, channel := range channels {
					sample := directionPCM[row/stride*directionStride+channel]
					analysis = append(analysis, sample)
					power := float64(sample) / 32768
					analysisPower += power * power
				}
			}
		}
		if len(analysis) < cap(analysis) {
			continue
		}
		// Smooth each microphone independently. High-frequency phase
		// differences can skew the delay estimate by a fraction of a sample.
		for i := 2 * mics; i < len(analysis)-2*mics; i++ {
			sum := int(analysis[i-2*mics]) + 4*int(analysis[i-mics]) + 6*int(analysis[i]) +
				4*int(analysis[i+mics]) + int(analysis[i+2*mics])
			filtered[i] = int16(sum / 16)
		}
		window := filtered[2*mics : len(analysis)-2*mics]
		var angle, confidence float64
		var ok bool
		if model == "CMCC-S1" {
			angle, confidence, ok = acoustics.S1Bearing(window, geometry)
			if playing && !ok {
				angle, confidence, ok = acoustics.S1PlaybackBearing(analysis, geometry)
			}
		} else {
			angle, ok = acoustics.Direction(window, mics, geometry)
		}
		cmccArray.Lock()
		currentAxes, _ := sl1Geometry(cmccArray.profile.Axes)
		if order == cmccArray.profile.Orientation && axes == currentAxes {
			cmccArray.directions.add(cmccDirectionFrame{at: now, power: analysisPower, angle: angle, confidence: confidence, valid: ok})
		}
		cmccArray.Unlock()
		analysis = analysis[:0]
		analysisPower = 0
	}
}

func cmccIdleOrMusicLights(now time.Time, prefs cmccRingSettings, playing, mediaMuted bool) [cmccRingLEDs][3]int {
	if !playing {
		if prefs.Standby {
			return cmccVoiceLights(prefs.Idle, nil)
		}
		return [cmccRingLEDs][3]int{}
	}
	if !prefs.Visualizer || mediaMuted {
		return [cmccRingLEDs][3]int{}
	}
	cmccArray.Lock()
	meter, at := cmccArray.music, cmccArray.musicAt
	cmccArray.Unlock()
	if now.Sub(at) >= 250*time.Millisecond || meter.Power < 1e-7 {
		return [cmccRingLEDs][3]int{}
	}
	var lights [cmccRingLEDs][3]int
	if prefs.Style == "spectrum" {
		palette := [7][3]int{{96, 0, 0}, {96, 26, 0}, {80, 72, 0}, {0, 80, 8}, {0, 65, 85}, {0, 15, 96}, {68, 0, 90}}
		if model == "CMCC-SL1" {
			strongest := 0
			for i, power := range meter.Bands {
				if power > meter.Bands[strongest] {
					strongest = i
				}
			}
			for ch, value := range palette[strongest] {
				lights[0][ch] = int(math.Round(float64(value) * cmccMusicStrength(meter.Power)))
			}
			return lights
		}
		for band, power := range meter.Bands {
			strength := cmccMusicStrength(power)
			for channel, value := range palette[band] {
				lights[band][channel] = int(math.Round(float64(value) * strength))
			}
		}
	} else {
		strength := cmccMusicStrength(meter.Power)
		if model == "CMCC-SL1" {
			lights[0] = [3]int{0, int(math.Round(80 * strength)), 0}
			return lights
		}
		count := max(1, int(math.Ceil(strength*cmccRingLEDs)))
		for pos := 0; pos < count; pos++ {
			red := 80 * pos / (cmccRingLEDs - 1)
			lights[pos] = [3]int{red, 80 - red, 0}
		}
	}
	return s1RingLightsByPWM(lights)
}

func cmccMusicStrength(power float64) float64 {
	return min(1, max(0, (10*math.Log10(max(power, 1e-10))+65)/45))
}

func validCMCCOrientation(order [4]int) bool {
	var seen uint8
	for _, channel := range order {
		if channel < 0 || channel >= 4 || seen&(1<<channel) != 0 {
			return false
		}
		seen |= 1 << channel
	}
	return true
}

func cmccCaptureAcoustics(seconds int, during func() error) ([]int16, error) {
	audio, _ := cmccSnapshot()
	if (audio.MicMuted || exists("/run/cmcc-mic-muted")) || cmccVoicePhase() != "idle" {
		return nil, errors.New("voice service must be idle with microphones enabled")
	}
	cmccArray.Lock()
	if cmccArray.record != nil || time.Since(cmccArray.last) > time.Second {
		cmccArray.Unlock()
		return nil, errors.New("microphone array unavailable or measurement already running")
	}
	queue := make(chan []int16, 128)
	cmccArray.record = queue
	cmccArray.Unlock()
	defer func() {
		cmccArray.Lock()
		cmccArray.record = nil
		cmccArray.Unlock()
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
	total := seconds * acoustics.Rate * arrayStride()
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

func saveCMCCAcoustics(profile cmccAcousticProfile) error {
	data, err := json.Marshal(profile)
	if err != nil {
		return err
	}
	if err := saveSetting("acoustics.json", data); err != nil {
		return err
	}
	if cmccArray.profile.Room != profile.Room {
		publishS1Echo(profile)
	}
	s1Cover = s1CoverSession{}
	cmccArray.profile = profile
	publishArrayGeometry(profile)
	cmccArray.directions.clear()
	return nil
}

// Restore just the four-channel order and the two median sweep statistics.
// Pointers distinguish a real zero from a missing or null measurement.
func decodeS1Calibration(decoder *json.Decoder) (cmccAcousticProfile, bool, error) {
	var in struct {
		MicrophoneMap []*int
		RoomRounds    int
		Profile       struct {
			DelayMs, DirectToReverbDb *float64
			// A snapshot may include diagnostics. Do not authorize an AEC offset
			// from uploaded measurements: only a fresh local sweep may do that.
			Array json.RawMessage
		}
		Replace bool
	}
	decoder.DisallowUnknownFields()
	bad := errors.New("invalid S1 calibration snapshot")
	var profile cmccAcousticProfile
	if decoder.Decode(&in) != nil || decoder.Decode(new(any)) != io.EOF ||
		len(in.MicrophoneMap) != 4 || in.RoomRounds != 3 ||
		in.Profile.DelayMs == nil || in.Profile.DirectToReverbDb == nil {
		return profile, false, bad
	}
	for i, ch := range in.MicrophoneMap {
		if ch == nil {
			return cmccAcousticProfile{}, false, bad
		}
		profile.Orientation[i] = *ch
	}
	delay, ratio := *in.Profile.DelayMs, *in.Profile.DirectToReverbDb
	if !validCMCCOrientation(profile.Orientation) || !(delay >= 0 && delay < 125 && ratio >= -100 && ratio <= 40) {
		return cmccAcousticProfile{}, false, bad
	}
	profile.RoomRounds = in.RoomRounds
	profile.Room = &acoustics.RoomProfile{DelayMs: delay, DirectToReverbDB: ratio}
	return profile, in.Replace, nil
}

func restoreS1Calibration(profile cmccAcousticProfile, replace bool) error {
	if configDir == runtimeDir || storageUnavailable {
		return errors.New("persistent settings unavailable")
	}
	if !measurementMu.TryLock() {
		return errors.New("measurement already running")
	}
	defer measurementMu.Unlock()
	cmccArray.Lock()
	defer cmccArray.Unlock()
	if !replace && (cmccArray.profile.Room != nil || cmccArray.profile.Orientation != [4]int{-1, -1, -1, -1}) {
		return errors.New("existing calibration requires explicit replacement")
	}
	return saveCMCCAcoustics(profile)
}

func calibrateCMCCRoom() error {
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
	device := "cmcc_speaker"
	if model == miniModel {
		device = "plug:cmcc_mix"
	}
	if model == "CMCC-SL1" {
		// The SL1 media path attenuates even a moderate sweep by 24 dB at the default volume.
		// Use the quiet, amplitude-limited sweep directly through the board's playback mixer.
		device = "spk"
	}
	rounds := 1
	if model == "CMCC-S1" {
		rounds = 3
	}
	defer func() {
		cmccArray.Lock()
		cmccArray.roomRound = 0
		cmccArray.Unlock()
	}()
	results := make([]acoustics.RoomProfile, 0, rounds)
	for round := 1; round <= rounds; round++ {
		if model == "CMCC-S1" && (cmccReceiverPlaying.Load() || time.Now().UnixNano() < cmccHAMediaUntil.Load()) {
			return errors.New("pause music before measuring room acoustics")
		}
		cmccArray.Lock()
		cmccArray.roomRound = round
		cmccArray.Unlock()
		room, err := measureCMCCRoom(device, f.Name())
		if err != nil {
			return err
		}
		results = append(results, room)
	}
	var room acoustics.RoomProfile
	if model == "CMCC-S1" {
		room, err = combineS1Room(results)
		if err != nil {
			return err
		}
	} else {
		room = medianRoom(results)
	}
	cmccArray.Lock()
	defer cmccArray.Unlock()
	profile := cmccArray.profile
	profile.Room = &room
	profile.RoomRounds = rounds
	return saveCMCCAcoustics(profile)
}

// Only scalar summaries are persisted. No raw recording goes to flash.
func medianRoom(results []acoustics.RoomProfile) acoustics.RoomProfile {
	var delays, ratios []float64
	for _, r := range results {
		delays = append(delays, r.DelayMs)
		ratios = append(ratios, r.DirectToReverbDB)
	}
	slices.Sort(delays)
	slices.Sort(ratios)
	return acoustics.RoomProfile{DelayMs: delays[len(delays)/2], DirectToReverbDB: ratios[len(ratios)/2]}
}

func measureCMCCRoom(device, path string) (acoustics.RoomProfile, error) {
	capture, err := cmccCaptureAcoustics(3, func() error {
		_, err := command(5, "aplay", "-q", "-t", "raw", "-f", "S16_LE", "-c", "1", "-r", "16000", "-D", device, path)
		return err
	})
	if err != nil {
		return acoustics.RoomProfile{}, err
	}
	if model == "CMCC-S1" {
		return acoustics.MeasureRoomArray(capture)
	}
	stride := arrayStride()
	frames := len(capture) / stride
	mic, ref := make([]int16, frames), make([]int16, frames)
	for i := range mic {
		row := i * stride
		mic[i] = capture[row]
		ref[i] = int16((int(capture[row+stride-2]) + int(capture[row+stride-1])) / 2)
	}
	return acoustics.MeasureRoom(mic, ref)
}

func resetS1Orientation() error {
	cmccArray.Lock()
	defer cmccArray.Unlock()
	profile := cmccArray.profile
	profile.Orientation = [4]int{-1, -1, -1, -1}
	return saveCMCCAcoustics(profile)
}

func calibrateCMCCOrientation(position int) error {
	if model == "CMCC-SL1" {
		return calibrateSL1Axis(position)
	}
	if position < 0 || position >= 4 {
		return errors.New("invalid position")
	}
	capture, err := cmccCaptureAcoustics(2, nil)
	if err != nil {
		return err
	}
	strongest, ok := acoustics.NearMicrophone(capture, arrayStride(), 4)
	if !ok {
		return errors.New("orientation signal unclear")
	}
	cmccArray.Lock()
	defer cmccArray.Unlock()
	profile := cmccArray.profile
	for i, channel := range profile.Orientation {
		if i != position && channel == strongest {
			return errors.New("microphone already mapped to another position")
		}
	}
	profile.Orientation[position] = strongest
	return saveCMCCAcoustics(profile)
}

func sl1Geometry(axes [2][]float64) (pos [6][2]float64, ready bool) {
	if len(axes[0]) != len(pos) || len(axes[1]) != len(pos) {
		return
	}
	var xx, yy, xy float64
	for i := range pos {
		x, y := axes[1][i], axes[0][i]
		pos[i] = [2]float64{x, y}
		xx += x * x
		yy += y * y
		xy += x * y
	}
	return pos, xx > .0004 && yy > .0004 && xx*yy-xy*xy > .15*xx*yy
}

// The first two indices also identify the two axes saved by earlier firmware.
var sl1BearingAngles = [8]int{0, 90, 180, 270, 30, 150, 210, 330}

func (profile cmccAcousticProfile) sl1Bearings() (samples [8][]float64) {
	if profile.Bearings != nil {
		return *profile.Bearings
	}
	copy(samples[:], profile.Axes[:])
	return
}

// Fit x and y against each measured projection x*sin(angle) + y*cos(angle).
// Collinear observations can be saved until another direction supplies the second axis.
func fitSL1Bearings(samples [8][]float64) (axes [2][]float64, err error) {
	var xx, xy, yy float64
	var xp, yp [6]float64
	for i, row := range samples {
		if len(row) != 6 {
			continue
		}
		x, y := math.Sincos(float64(sl1BearingAngles[i]) * math.Pi / 180)
		xx += x * x
		xy += x * y
		yy += y * y
		for j, projection := range row {
			xp[j] += x * projection
			yp[j] += y * projection
		}
	}
	det := xx*yy - xy*xy
	if det < .1 {
		return axes, nil
	}
	axes = [2][]float64{make([]float64, 6), make([]float64, 6)}
	for ch := range xp {
		axes[0][ch] = (xx*yp[ch] - xy*xp[ch]) / det
		axes[1][ch] = (yy*xp[ch] - xy*yp[ch]) / det
	}
	if _, ok := sl1Geometry(axes); !ok {
		return axes, errors.New("inconsistent microphone directions")
	}
	for i, row := range samples {
		if len(row) != 6 {
			continue
		}
		x, y := math.Sincos(float64(sl1BearingAngles[i]) * math.Pi / 180)
		var residual float64
		for ch, projection := range row {
			residual += math.Pow(projection-x*axes[1][ch]-y*axes[0][ch], 2)
		}
		// One 16 kHz sample corresponds to approximately 21 mm of propagation.
		if math.Sqrt(residual/6) > 343./acoustics.Rate {
			return axes, errors.New("inconsistent microphone directions")
		}
	}
	return axes, nil
}

func calibrateSL1Axis(axis int) error {
	if axis < 0 || axis >= len(sl1BearingAngles) {
		return errors.New("invalid SL1 calibration direction")
	}
	pcm, err := cmccCaptureAcoustics(2, nil)
	if err != nil {
		return err
	}
	values, ok := acoustics.MeasureAxis(pcm, 8, 6)
	if !ok {
		return errors.New("no consistent voice direction")
	}
	cmccArray.Lock()
	defer cmccArray.Unlock()
	profile := cmccArray.profile
	samples := profile.sl1Bearings()
	samples[axis] = values
	axes, err := fitSL1Bearings(samples)
	if err != nil {
		return err
	}
	profile.Axes, profile.Bearings = axes, &samples
	return saveCMCCAcoustics(profile)
}
