// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"net"
	"os"
	"strconv"
	"sync"
	"time"

	"cmcc-speaker/webui/internal/acoustics"
)

const (
	cmccArraySocket      = "/run/cmcc-ha-data/array.sock"
	arrayGeometryFile    = "cmcc-mic-geometry.json"
	roomAcousticsRuntime = "cmcc-room-acoustics.json"

	cmccArrayPeriod = 160

	cmccDirectionAge          = 1500 * time.Millisecond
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

type cmccAcousticProfile struct {
	Bearings     *[8][]float64          `json:"bearings,omitempty"`
	Axes         [2][]float64           `json:"axes,omitempty"`
	Orientation  [4]int                 `json:"orientation"`
	DOAOffsetDeg int                    `json:"doaOffsetDeg,omitempty"`
	RoomBaseline map[string]float64     `json:"roomBaseline,omitempty"`
	Room         *acoustics.RoomProfile `json:"room,omitempty"`
}

type coveredCalStatus struct {
	Active    bool   `json:"active"`
	Step      int    `json:"step"`
	StepName  string `json:"stepName"`
	Listening bool   `json:"listening"`
	Mapped    [4]int `json:"mapped"`
	Message   string `json:"message"`
	Error     string `json:"error,omitempty"`
	Done      bool   `json:"done"`
}

var cmccArray struct {
	sync.Mutex
	profile        cmccAcousticProfile
	record         chan []int16
	last           time.Time
	wakeMeter      *cmccWakeMeter
	referenceReady bool
	micPower       [6]float64
	music          acoustics.PlaybackMeter
	musicAt        time.Time
	directions     cmccDirectionHistory
	echoRevision   uint64
	echoDelayMs    float64
	echoEarlyIR    [4][]float32
	coveredCal     coveredCalStatus
	coveredCancel  context.CancelFunc
}

func cmccArrayReady() bool {
	cmccArray.Lock()
	defer cmccArray.Unlock()
	return !cmccArray.last.IsZero() && time.Since(cmccArray.last) < time.Second
}

type cmccDirectionFrame struct {
	at         time.Time
	power      float64
	angle      float64
	confidence float64
	ildDb      float64
	valid      bool
}

type cmccDirectionEstimate struct {
	Angle     float64 `json:"angle"`
	Proximity float64 `json:"proximity"`
	LevelDbfs float64 `json:"levelDbfs"`
	Coherence float64 `json:"coherence"`
}

func clamp01(v float64) float64 {
	return min(1, max(0, v))
}

// estimateVoiceProximity combines speech RMS level, multi-pair TDOA coherence,
// and inter-microphone level difference (near-field 1/r drop across the 70 mm array)
// into a normalized [0, 1] proximity score (0 = far, 1 = close).
func estimateVoiceProximity(levelDbfs, coherence, ildDb float64) float64 {
	levelProx := clamp01((levelDbfs - (-48.0)) / 28.0)
	cohProx := clamp01((coherence - 0.35) / 0.50)
	ildProx := clamp01((ildDb - 1.0) / 4.0)
	return clamp01(0.65*levelProx + 0.20*cohProx + 0.15*ildProx)
}

// Keep ~1.9 seconds of 40 ms estimates without allocating on capture.
type cmccDirectionHistory struct {
	frames       [48]cmccDirectionFrame
	next         int
	blockedUntil time.Time
}

func (h *cmccDirectionHistory) clear() {
	clear(h.frames[:])
	h.next = 0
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

func (h *cmccDirectionHistory) locate(now time.Time, mics int) (cmccDirectionEstimate, bool) {
	var zero cmccDirectionEstimate
	if now.Before(h.blockedUntil) {
		return zero, false
	}
	var peak float64
	for _, frame := range h.frames {
		if now.Sub(frame.at) < cmccDirectionAge {
			peak = max(peak, frame.power)
		}
	}
	var voiced [48]cmccDirectionFrame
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
		return zero, false
	}

	var clusterPower, peakClusterPower, cohSum, ildSum float64
	var clusterCount int
	for _, frame := range voiced[:count] {
		if math.Abs(math.Remainder(frame.angle-bestAngle, 360)) <= radius {
			clusterPower += frame.power
			peakClusterPower = max(peakClusterPower, frame.power)
			cohSum += frame.confidence * frame.power
			ildSum += frame.ildDb * frame.power
			clusterCount++
		}
	}
	if clusterCount == 0 || clusterPower <= 0 {
		return zero, false
	}
	meanClusterPower := clusterPower / float64(clusterCount)
	estFramePower := 0.5*peakClusterPower + 0.5*meanClusterPower
	perMicPower := estFramePower / float64(4*cmccArrayPeriod*max(mics, 1))
	levelDbfs := 10 * math.Log10(max(perMicPower, 1e-10))
	coherence := cohSum / clusterPower
	ildDb := ildSum / clusterPower
	return cmccDirectionEstimate{
		Angle:     math.Mod(bestAngle+360, 360),
		Proximity: estimateVoiceProximity(levelDbfs, coherence, ildDb),
		LevelDbfs: levelDbfs,
		Coherence: coherence,
	}, true
}

func (h *cmccDirectionHistory) direction(now time.Time) (float64, bool) {
	est, ok := h.locate(now, arrayMicCount())
	return est.Angle, ok
}

// currentWakeSpeechBeam maps the latest top-mic DOA estimate (clockwise
// 0° = +Y, matching C++ ArrayBeamformer) to a cardinal beam index 0..3.
func currentWakeSpeechBeam(now time.Time) int {
	if model != "CMCC-S1" {
		return -1
	}
	cmccArray.Lock()
	est, ok := cmccArray.directions.locate(now, arrayMicCount())
	cmccArray.Unlock()
	if !ok {
		return -1
	}
	b := int(math.Round(est.Angle/90.0)) % 4
	if b < 0 {
		b += 4
	}
	return b
}

func setLVASpeechBeam(beam int) {
	if beam < -1 || beam > 3 {
		return
	}
	conn, err := net.DialUnix("unixgram", nil, &net.UnixAddr{Name: "/tmp/lva-control.sock", Net: "unixgram"})
	if err != nil {
		return
	}
	defer conn.Close()
	_ = conn.SetWriteDeadline(time.Now().Add(50 * time.Millisecond))
	_, _ = conn.Write([]byte("CMCC_SPEECH_BEAM:" + strconv.Itoa(beam)))
}

func (h *cmccDirectionHistory) debugStats(now time.Time, mics int) (recent, valid, voiced int, peakDbfs float64) {
	var peak float64
	for _, frame := range h.frames {
		if now.Sub(frame.at) < cmccDirectionAge {
			recent++
			if frame.valid {
				valid++
			}
			peak = max(peak, frame.power)
		}
	}
	for _, frame := range h.frames {
		if frame.valid && now.Sub(frame.at) < cmccDirectionAge && frame.power >= peak/8 {
			voiced++
		}
	}
	perMicPower := peak / float64(4*cmccArrayPeriod*max(mics, 1))
	peakDbfs = 10 * math.Log10(max(perMicPower, 1e-10))
	return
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

func publishRoomAcoustics(room *acoustics.RoomProfile) {
	if room == nil || room.DelayMs <= 0 {
		return
	}
	payload := map[string]any{
		"delayMs":          room.DelayMs,
		"directToReverbDb": room.DirectToReverbDB,
		"coherence":        room.Coherence,
		"updatedAt":        room.UpdatedAt,
	}
	data, _ := json.Marshal(payload)
	if err := saveSettingAt("/run", roomAcousticsRuntime, data); err != nil {
		fmt.Fprintln(os.Stderr, "room acoustics runtime:", err)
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
	if model == "CMCC-S1" && !validCMCCOrientation(cmccArray.profile.Orientation) {
		// Hardware-verified CMCC-S1 physical microphone wiring:
		// 12:00 Mute=ch0, 3:00 Vol+=ch1, 6:00 Call=ch2, 9:00 Vol-=ch3.
		cmccArray.profile.Orientation = [4]int{0, 1, 2, 3}
	}
	if cmccArray.profile.Room != nil && cmccArray.profile.Room.DelayMs > 0 {
		cmccArray.echoDelayMs = cmccArray.profile.Room.DelayMs
		cmccArray.echoRevision++
		publishRoomAcoustics(cmccArray.profile.Room)
	}
	publishArrayGeometry(cmccArray.profile)
	cmccArray.Unlock()
	stride, mics := arrayStride(), arrayMicCount()
	ref := stride - 2
	frame := make([]byte, cmccArrayPeriod*stride*2)
	samples := make([]int16, len(frame)/2)
	positions := cmccMicPositions[:]
	analysis := make([]int16, 0, 4*cmccArrayPeriod*mics)
	var lastAxes [6][2]float64
	analysisOrder := [4]int{-1, -1, -1, -1}
	var analysisPower float64
	var analysisChPower [6]float64
	var playbackUntil time.Time
	var wasPlaying bool
	var echo acoustics.PlaybackEcho
	var appliedEchoRev uint64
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
		if gap || playing != wasPlaying || order != analysisOrder || axes != lastAxes {
			lastAxes = axes
			analysisOrder = order
			cmccArray.directions.clear()
			analysis = analysis[:0]
			analysisPower = 0
			analysisChPower = [6]float64{}
		}
		wasPlaying = playing
		if gap {
			cmccArray.wakeMeter = nil
			playbackCount = 0
			echo = acoustics.PlaybackEcho{}
			appliedEchoRev = 0
		}
		if cmccArray.echoRevision != appliedEchoRev && cmccArray.echoDelayMs > 0 {
			echo.Configure(cmccArray.echoDelayMs, cmccArray.echoEarlyIR)
			appliedEchoRev = cmccArray.echoRevision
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
			analysisChPower = [6]float64{}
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
				for chIdx, channel := range channels {
					sample := directionPCM[row/stride*directionStride+channel]
					analysis = append(analysis, sample)
					power := float64(sample) / 32768
					sq := power * power
					analysisPower += sq
					analysisChPower[chIdx] += sq
				}
			}
		}
		if len(analysis) < cap(analysis) {
			continue
		}
		minCh, maxCh := analysisChPower[0], analysisChPower[0]
		for _, chP := range analysisChPower[1:mics] {
			minCh = min(minCh, chP)
			maxCh = max(maxCh, chP)
		}
		ildDb := min(12.0, max(0.0, 10*math.Log10(max(maxCh, 1e-12)/max(minCh, 1e-12))))
		angle, conf, ok := acoustics.DirectionWithConfidence(analysis, mics, geometry)
		cmccArray.Lock()
		currentAxes, _ := sl1Geometry(cmccArray.profile.Axes)
		if order == cmccArray.profile.Orientation && axes == currentAxes {
			cmccArray.directions.add(cmccDirectionFrame{
				at:         now,
				power:      analysisPower,
				angle:      angle,
				confidence: conf,
				ildDb:      ildDb,
				valid:      ok,
			})
		}
		cmccArray.Unlock()
		analysis = analysis[:0]
		analysisPower = 0
		analysisChPower = [6]float64{}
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
	cmccArray.profile = profile
	publishArrayGeometry(profile)
	cmccArray.directions.clear()
	return nil
}

func calibrateCMCCRoom() error {
	_, err := calibrateCMCCRoomWithSource("manual")
	return err
}

func calibrateCMCCRoomWithSource(source string) (played bool, err error) {
	for _, receiver := range mediaStatus() {
		if receiver.State == "playing" {
			return false, errors.New("pause music before measuring room acoustics")
		}
	}
	if model == "CMCC-S1" {
		chimeID := cmccSoundPreferences().StartupChime
		chimePath := cmccStartupChimePath("/usr/share/cmcc-s1/sounds", chimeID)
		capture, err := cmccCaptureAcoustics(6, func() error {
			played = true
			_, err := command(8, "aplay", "-q", "-D", "cmcc_prompt", "-B", "80000", "-F", "20000", chimePath)
			return err
		})
		if err != nil {
			return played, err
		}
		cmccArray.Lock()
		baseline := cmccArray.profile.RoomBaseline
		prev := cmccArray.profile.Room
		cmccArray.Unlock()

		room, earlyIRs, err := acoustics.MeasureRoomArray(capture, arrayStride(), 4, baseline)
		if err != nil {
			return played, err
		}
		room.Source = source
		room.UpdatedAt = time.Now().Unix()

		// Quality Gate: never let a noisy boot overwrite a good saved room calibration.
		if source == "boot" && !room.QualityOK && prev != nil && prev.QualityOK {
			log.Printf("CMCC-S1 boot room calibration ignored (low coherence %.2f); keeping previous calibration", room.Coherence)
			return played, nil
		}

		// Gentle EMA smoothing on boot when the speaker has not been moved significantly.
		if source == "boot" && room.QualityOK && prev != nil && prev.QualityOK && len(prev.BandsDB) > 0 && len(room.BandsDB) > 0 {
			maxShift := 0.0
			for k, v := range room.BandsDB {
				if pv, ok := prev.BandsDB[k]; ok {
					maxShift = max(maxShift, math.Abs(v-pv))
				}
			}
			if maxShift <= 3.0 {
				for k, v := range room.BandsDB {
					if pv, ok := prev.BandsDB[k]; ok {
						room.BandsDB[k] = math.Round((0.65*v+0.35*pv)*100) / 100
					}
				}
				base := baseline
				if len(base) == 0 {
					base = acoustics.DefaultS1BaselineDB
				}
				room.RoomEQHalfDB = acoustics.ComputeRoomEQ(room.BandsDB, base, room.Coherence)
			}
		}

		cmccArray.Lock()
		profile := cmccArray.profile
		profile.Room = &room
		saveErr := saveCMCCAcoustics(profile)
		if saveErr == nil {
			cmccArray.echoDelayMs = room.DelayMs
			cmccArray.echoEarlyIR = earlyIRs
			cmccArray.echoRevision++
			publishRoomAcoustics(&room)
		}
		cmccArray.Unlock()
		if saveErr != nil {
			return played, saveErr
		}
		if room.QualityOK {
			if eqErr := applyRoomEQCurve(room.RoomEQHalfDB); eqErr != nil {
				log.Printf("apply room EQ: %v", eqErr)
			}
		}
		return played, nil
	}

	// Legacy sweep calibration for CMCC-SL1 and CMCC-MINI S1I.
	f, err := os.CreateTemp("/run/cmcc-ha-data", "sweep-*.pcm")
	if err != nil {
		return false, err
	}
	defer os.Remove(f.Name())
	sweep := acoustics.Sweep()
	err = binary.Write(f, binary.LittleEndian, sweep)
	closeErr := f.Close()
	if err := errors.Join(err, closeErr); err != nil {
		return false, err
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
	capture, err := cmccCaptureAcoustics(3, func() error {
		played = true
		_, err := command(5, "aplay", "-q", "-t", "raw", "-f", "S16_LE", "-c", "1", "-r", "16000", "-D", device, f.Name())
		return err
	})
	if err != nil {
		return played, err
	}
	frames := len(capture) / arrayStride()
	mic, ref := make([]int16, frames), make([]int16, frames)
	for i := range mic {
		row := i * arrayStride()
		mic[i] = capture[row]
		ref[i] = int16((int(capture[row+arrayStride()-2]) + int(capture[row+arrayStride()-1])) / 2)
	}
	room, err := acoustics.MeasureRoom(mic, ref)
	if err != nil {
		return played, err
	}
	room.UpdatedAt = time.Now().Unix()
	cmccArray.Lock()
	defer cmccArray.Unlock()
	profile := cmccArray.profile
	profile.Room = &room
	return played, saveCMCCAcoustics(profile)
}

func setCMCCRoomBaseline(mode string) error {
	cmccArray.Lock()
	profile := cmccArray.profile
	switch mode {
	case "current":
		if profile.Room == nil || len(profile.Room.BandsDB) == 0 {
			cmccArray.Unlock()
			return errors.New("measure room acoustics first before setting baseline")
		}
		cp := make(map[string]float64, len(profile.Room.BandsDB))
		for k, v := range profile.Room.BandsDB {
			cp[k] = v
		}
		profile.RoomBaseline = cp
		profile.Room.RoomEQHalfDB = acoustics.ComputeRoomEQ(profile.Room.BandsDB, cp, profile.Room.Coherence)
	case "default":
		profile.RoomBaseline = nil
		if profile.Room != nil && len(profile.Room.BandsDB) > 0 {
			profile.Room.RoomEQHalfDB = acoustics.ComputeRoomEQ(profile.Room.BandsDB, acoustics.DefaultS1BaselineDB, profile.Room.Coherence)
		}
	default:
		cmccArray.Unlock()
		return errors.New("expected current or default baseline mode")
	}
	err := saveCMCCAcoustics(profile)
	var eq [10]int
	hasRoom := profile.Room != nil && profile.Room.QualityOK
	if hasRoom {
		eq = profile.Room.RoomEQHalfDB
	}
	cmccArray.Unlock()
	if err != nil {
		return err
	}
	if hasRoom {
		_ = applyRoomEQCurve(eq)
	}
	return nil
}

func setCMCCDOAOffset(deg int) error {
	if deg < -45 || deg > 45 {
		return errors.New("DOA offset must be between -45 and 45 degrees")
	}
	cmccArray.Lock()
	defer cmccArray.Unlock()
	profile := cmccArray.profile
	profile.DOAOffsetDeg = deg
	return saveCMCCAcoustics(profile)
}

func resetCMCCOrientation() error {
	cmccArray.Lock()
	defer cmccArray.Unlock()
	profile := cmccArray.profile
	if model == "CMCC-S1" {
		profile.Orientation = [4]int{0, 1, 2, 3}
	} else {
		profile.Orientation = [4]int{-1, -1, -1, -1}
	}
	profile.DOAOffsetDeg = 0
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
	prev := profile.Orientation[position]
	for i, channel := range profile.Orientation {
		if i != position && channel == strongest {
			// Clear or swap the conflicting slot instead of deadlocking re-calibration.
			if prev >= 0 && prev < 4 {
				profile.Orientation[i] = prev
			} else {
				profile.Orientation[i] = -1
			}
		}
	}
	profile.Orientation[position] = strongest
	return saveCMCCAcoustics(profile)
}

var coveredStepNames = [4]string{"12点 静音键孔", "3点 音量+键孔", "6点 电话键孔", "9点 音量-键孔"}

func cancelCoveredMicCalibration() {
	cmccArray.Lock()
	cancel := cmccArray.coveredCancel
	cmccArray.coveredCancel = nil
	cmccArray.coveredCal.Active = false
	cmccArray.coveredCal.Listening = false
	cmccArray.coveredCal.Message = ""
	cmccArray.Unlock()
	if cancel != nil {
		cancel()
	}
}

func startCoveredMicCalibration() error {
	if model != "CMCC-S1" && model != miniModel {
		return errors.New("covered-mic calibration is for 4-microphone speakers")
	}
	audio, _ := cmccSnapshot()
	if (audio.MicMuted || exists("/run/cmcc-mic-muted")) || cmccVoicePhase() != "idle" {
		return errors.New("voice service must be idle with microphones enabled")
	}
	if !cmccArrayReady() {
		return errors.New("microphone array unavailable")
	}
	cancelCoveredMicCalibration()

	ctx, cancel := context.WithCancel(context.Background())
	cmccArray.Lock()
	if cmccArray.record != nil {
		cmccArray.Unlock()
		cancel()
		return errors.New("another acoustic measurement is already running")
	}
	queue := make(chan []int16, 128)
	cmccArray.record = queue
	cmccArray.coveredCancel = cancel
	cmccArray.coveredCal = coveredCalStatus{
		Active:   true,
		Step:     0,
		StepName: coveredStepNames[0],
		Mapped:   [4]int{-1, -1, -1, -1},
		Message:  "请用指腹稳稳堵住【12点 静音键孔】，然后正常说出唤醒词或任意一句话",
	}
	cmccArray.Unlock()

	go runCoveredMicCalibration(ctx, queue)
	return nil
}

func runCoveredMicCalibration(ctx context.Context, queue chan []int16) {
	defer func() {
		cmccArray.Lock()
		if cmccArray.record == queue {
			cmccArray.record = nil
		}
		cmccArray.coveredCal.Active = false
		cmccArray.coveredCal.Listening = false
		cmccArray.coveredCancel = nil
		cmccArray.Unlock()
	}()

	stride := arrayStride()
	mapped := [4]int{-1, -1, -1, -1}
	used := [4]bool{}
	const vadThresh = 0.015 // ~ -36.5 dBFS on the 2nd-loudest uncovered channel
	const captureFrames = acoustics.Rate * 14 / 10

	setStatus := func(step int, listening bool, msg, errMsg string, done bool) {
		cmccArray.Lock()
		cmccArray.coveredCal.Step = step
		if step >= 0 && step < 4 {
			cmccArray.coveredCal.StepName = coveredStepNames[step]
		}
		cmccArray.coveredCal.Listening = listening
		cmccArray.coveredCal.Mapped = mapped
		cmccArray.coveredCal.Message = msg
		cmccArray.coveredCal.Error = errMsg
		cmccArray.coveredCal.Done = done
		cmccArray.Unlock()
	}

	drain := func(d time.Duration) bool {
		t := time.NewTimer(d)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return false
			case <-queue:
			case <-t.C:
				return true
			}
		}
	}

	for step := 0; step < 3; {
		setStatus(step, false, fmt.Sprintf("请用指腹稳稳堵住【%s】，正常说出唤醒词或一句话", coveredStepNames[step]), "", false)
		stepDeadline := time.NewTimer(45 * time.Second)
		triggered := false
		var buf []int16
		var ring [][]int16 // 200 ms pre-roll
		hotFrames := 0

		for !triggered {
			select {
			case <-ctx.Done():
				stepDeadline.Stop()
				return
			case <-stepDeadline.C:
				setStatus(step, false, "", "等待语音超时，已结束校准", false)
				return
			case frame := <-queue:
				ring = append(ring, frame)
				if len(ring) > 20 {
					ring = ring[1:]
				}
				// Monitor 2nd-loudest mic RMS so covering ch 0 never blocks VAD!
				var rms [4]float64
				rows := len(frame) / stride
				for r := 0; r < rows; r++ {
					for ch := 0; ch < 4; ch++ {
						v := float64(frame[r*stride+ch]) / 32768.0
						rms[ch] += v * v
					}
				}
				for ch := 0; ch < 4; ch++ {
					rms[ch] = math.Sqrt(rms[ch] / float64(max(rows, 1)))
				}
				// Find 2nd largest RMS among the 4 mics.
				first, second := 0.0, 0.0
				for _, v := range rms {
					if v > first {
						second, first = first, v
					} else if v > second {
						second = v
					}
				}
				if second >= vadThresh {
					hotFrames++
					if hotFrames >= 6 { // 60 ms sustained voice
						triggered = true
						setStatus(step, true, fmt.Sprintf("正在识别【%s】...", coveredStepNames[step]), "", false)
						buf = make([]int16, 0, (captureFrames+3200)*stride)
						for _, f := range ring {
							buf = append(buf, f...)
						}
					}
				} else {
					hotFrames = 0
				}
			}
		}
		stepDeadline.Stop()

		// Capture 1.4 seconds of speech after trigger.
		capTimer := time.NewTimer(3 * time.Second)
		for len(buf) < captureFrames*stride {
			select {
			case <-ctx.Done():
				capTimer.Stop()
				return
			case <-capTimer.C:
				setStatus(step, false, "", "麦克风数据流中断", false)
				return
			case frame := <-queue:
				buf = append(buf, frame...)
			}
		}
		capTimer.Stop()

		ch, ok := acoustics.CoveredMicrophone(buf, stride, 4)
		if !ok {
			setStatus(step, false, fmt.Sprintf("未清晰识别【%s】，请确保指腹完全贴紧该孔后重说一次", coveredStepNames[step]), "", false)
			if !drain(700 * time.Millisecond) {
				return
			}
			continue
		}
		if used[ch] {
			setStatus(step, false, fmt.Sprintf("检测到重复通道 ch%d，请确认手指已移到【%s】后重说一次", ch, coveredStepNames[step]), "", false)
			if !drain(700 * time.Millisecond) {
				return
			}
			continue
		}
		mapped[step] = ch
		used[ch] = true
		step++
		playCMCCPrompt(cmccVolumePrompt)
		if step < 3 {
			setStatus(step, false, fmt.Sprintf("已锁定！请将手指移至【%s】...", coveredStepNames[step]), "", false)
			if !drain(1400 * time.Millisecond) {
				return
			}
		}
	}

	// Auto-infer the 4th microphone (9:00 Vol- hole).
	for ch := 0; ch < 4; ch++ {
		if !used[ch] {
			mapped[3] = ch
			break
		}
	}
	if !validCMCCOrientation(mapped) {
		setStatus(3, false, "", "通道映射校验失败，请重试", false)
		return
	}
	cmccArray.Lock()
	profile := cmccArray.profile
	profile.Orientation = mapped
	err := saveCMCCAcoustics(profile)
	cmccArray.Unlock()
	if err != nil {
		setStatus(3, false, "", err.Error(), false)
		return
	}
	playCMCCPrompt(cmccWakePrompt)
	setStatus(3, false, fmt.Sprintf("校准完成！通道映射已保存为 [%d, %d, %d, %d]", mapped[0], mapped[1], mapped[2], mapped[3]), "", true)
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
