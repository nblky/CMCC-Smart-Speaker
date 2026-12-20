// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"math"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type integrationConfig struct {
	ESPhome  int `json:"esphome_enabled"`
	Sendspin int `json:"sendspin_enabled"`
}

func integrationPreferences() integrationConfig {
	var prefs integrationConfig
	if data, err := os.ReadFile("/data/conf/preferences.json"); err == nil {
		_ = json.Unmarshal(data, &prefs)
	}
	return prefs
}

func cmccIntegrations() map[string]any {
	wifi, _ := wpa("STATUS")
	address := fields(wifi)["ip_address"]
	listeners, _ := command(2, "netstat", "-lnt")
	var esphome, sendspin bool
	for _, line := range strings.Split(listeners, "\n") {
		columns := strings.Fields(line)
		if len(columns) < 6 || (columns[0] != "tcp" && columns[0] != "tcp6") || columns[5] != "LISTEN" {
			continue
		}
		switch {
		case strings.HasSuffix(columns[3], ":6053"):
			esphome = true
		case strings.HasSuffix(columns[3], ":8928"):
			sendspin = true
		}
	}
	prefs := integrationPreferences()
	return map[string]any{"address": address, "esphome": esphome, "sendspin": sendspin,
		"esphomeEnabled": prefs.ESPhome != 0, "sendspinEnabled": prefs.Sendspin != 0}
}

func setCMCCIntegration(service string, value *int) error {
	if value == nil || (*value != 0 && *value != 1) {
		return errors.New("expected 0 or 1")
	}
	var prefix string
	switch service {
	case "esphome":
		prefix = "CMCC_ESPHOME:"
	case "sendspin":
		prefix = "CMCC_SENDSPIN:"
	default:
		return errors.New("unknown integration")
	}
	return sendCMCCVoiceControl(prefix + strconv.Itoa(*value))
}

func sendCMCCVoiceControl(message string) error {
	temp, err := os.MkdirTemp("/run", "cmcc-integration-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(temp)
	conn, err := net.DialUnix("unixgram", &net.UnixAddr{Name: filepath.Join(temp, "reply"), Net: "unixgram"},
		&net.UnixAddr{Name: "/tmp/lva-control.sock", Net: "unixgram"})
	if err != nil {
		return errors.New("voice and music service unavailable")
	}
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
		return err
	}
	if _, err := conn.Write([]byte(message)); err != nil {
		return err
	}
	var reply [16]byte
	n, err := conn.Read(reply[:])
	if err != nil {
		return err
	}
	if string(reply[:n]) != "OK" {
		return errors.New("voice and music service rejected the command")
	}
	return nil
}

func cmccVoicePhase() string {
	if model == miniModel {
		return miniWakePhase()
	}
	if model == "CMCC-S1" && aiAssistantActive() {
		return aiAssistantPhase()
	}
	phase, _, _ := strings.Cut(read("/run/cmcc-ha-data/voice-state"), " ")
	switch phase {
	case "idle", "listening", "thinking", "speaking", "error":
		pid, err := strconv.Atoi(read("/run/cmcc-ha/voice.pid"))
		if err == nil && pid > 0 {
			program, err := os.Readlink("/proc/" + strconv.Itoa(pid) + "/exe")
			if err == nil && program == "/usr/bin/linux-voice-assistant-cpp" {
				return phase
			}
		}
	}
	return "offline"
}

func cmccRecentVoiceLocation(now time.Time) *cmccDirectionEstimate {
	cmccArray.Lock()
	defer cmccArray.Unlock()
	est, ok := cmccArray.directions.locate(now, arrayMicCount())
	if !ok {
		return nil
	}
	// Direction estimates start at the top microphone. Report angles from the bottom,
	// applying the user's fine-tuning DOA offset.
	est.Angle = math.Mod(est.Angle+180+float64(cmccArray.profile.DOAOffsetDeg)+360, 360)
	return &est
}

func cmccRecentVoiceDirection(now time.Time) *float64 {
	loc := cmccRecentVoiceLocation(now)
	if loc == nil {
		return nil
	}
	return &loc.Angle
}

func cmccDirectionDebugStats(now time.Time) (recent, valid, voiced int, peakDbfs float64) {
	cmccArray.Lock()
	defer cmccArray.Unlock()
	return cmccArray.directions.debugStats(now, arrayMicCount())
}

type cmccWakeMeter struct {
	at               time.Time
	EchoActive       bool               `json:"echoActive"`
	ReferenceActive  bool               `json:"referenceActive"`
	SpatialWake      bool               `json:"spatialWake"`
	CaptureGaps      uint32             `json:"captureGaps"`
	MicPeak          float64            `json:"micPeakDbfs"`
	ClippedSamples   uint32             `json:"clippedSamples"`
	ProcessingErrors uint32             `json:"processingErrors"`
	DroppedFrames    uint32             `json:"droppedFrames"`
	Reference        [2]float64         `json:"referenceDbfs"`
	Primary          float64            `json:"primaryDbfs"`
	Beams            []float64          `json:"beamDbfs,omitempty"`
	Capture          *cmccWakeCapture   `json:"capture,omitempty"`
	Detectors        []cmccWakeDetector `json:"detectors,omitempty"`
}

type cmccWakeDetector struct {
	ConfirmedFrames uint32 `json:"confirmedFrames"`
	Hits            uint32 `json:"hits"`
	SendErrors      uint32 `json:"sendErrors"`
}

type cmccWakeCapture struct {
	Xruns        uint32 `json:"xruns"`
	PartialReads uint32 `json:"partialReads"`
	Interrupts   uint32 `json:"interrupts"`
	Periods      uint32 `json:"periods"`
	OverBudget   uint32 `json:"overBudget"`
	MeanUs       uint32 `json:"meanUs"`
	MaxUs        uint32 `json:"maxUs"`
}

// WAK2 appends timing to WAK1. WAK3 adds primary and four beam counters,
// confirmed by the helper in blocks of 64 frames (256 samples per frame).
// WAK4 reports whether the playback array supplied the latest wake frame.
func decodeCMCCWakeMeter(packet []byte, now time.Time) *cmccWakeMeter {
	if len(packet) < 4 {
		return nil
	}
	version := string(packet[:4])
	if !(version == "WAK1" && len(packet) == 64 || version == "WAK2" && len(packet) == 92 ||
		version == "WAK3" && len(packet) == 152 || version == "WAK4" && len(packet) == 156) {
		return nil
	}
	word := func(i int) uint32 { return binary.LittleEndian.Uint32(packet[i*4:]) }
	if word(1) > 1 || word(2) > 1 || word(3) > 1 || word(5) > 32768 {
		return nil
	}
	db := func(power float64) float64 { return 10 * math.Log10(max(power, 1)/(32768*32768)) }
	m := &cmccWakeMeter{
		at: now, EchoActive: word(1) == 1, ReferenceActive: word(2) == 1,
		CaptureGaps: word(4), MicPeak: db(float64(word(5)) * float64(word(5))),
		ClippedSamples: word(6), ProcessingErrors: word(7), DroppedFrames: word(8),
		Reference: [2]float64{db(float64(word(9))), db(float64(word(10)))},
		Primary:   db(float64(word(11))),
	}
	if word(3) == 1 {
		for i := 12; i < 16; i++ {
			m.Beams = append(m.Beams, db(float64(word(i))))
		}
	}
	if version != "WAK1" {
		m.Capture = &cmccWakeCapture{
			Xruns: word(16), PartialReads: word(17), Interrupts: word(18), Periods: word(19),
			OverBudget: word(20), MeanUs: word(21), MaxUs: word(22),
		}
	}
	if version == "WAK4" {
		if word(38) > word(3) || word(38) > word(2) {
			return nil
		}
		m.SpatialWake = word(38) == 1
	}
	if version == "WAK3" || version == "WAK4" {
		for i := 23; i < 38; i += 3 {
			m.Detectors = append(m.Detectors, cmccWakeDetector{
				ConfirmedFrames: word(i), Hits: word(i + 1), SendErrors: word(i + 2),
			})
		}
	}
	return m
}

func (m *cmccWakeMeter) current(now time.Time, ready bool, phase string) *cmccWakeMeter {
	if m == nil || !ready || phase == "muted" || phase == "offline" || now.Sub(m.at) >= time.Second {
		return nil
	}
	return m
}

func cmccVoiceStatus() map[string]any {
	phase := cmccVoicePhase()
	esphome := sharedVoiceBoard() && integrationPreferences().ESPhome != 0
	audio, _ := cmccSnapshot()
	if (audio.MicMuted || exists("/run/cmcc-mic-muted")) && phase != "offline" {
		phase = "muted"
	}
	var direction *float64
	var proximity *float64
	var lastWakeDOA *s1WakeDOARecord
	var lights [cmccRingLEDs][3]int
	now := time.Now()
	cmccRing.Lock()
	wakeGlow := !singleZoneSpeakerLights() && cmccRing.voicePhase == "" && !cmccRing.wakeUntil.IsZero() && now.Before(cmccRing.wakeUntil)
	if cmccRing.voicePhase == phase || wakeGlow {
		if cmccRing.direction != nil {
			d := *cmccRing.direction
			direction = &d
		}
		if cmccRing.hasProximity {
			p := cmccRing.proximity
			proximity = &p
		}
		lights = s1RingLightsByPosition(cmccRing.display)
	}
	if cmccRing.lastWakeDOA != nil {
		rec := *cmccRing.lastWakeDOA
		lastWakeDOA = &rec
	}
	cmccRing.Unlock()
	var ringFrame any = lights
	if model == miniModel {
		ringFrame = speakerRingFrame()
	}
	cmccArray.Lock()
	defer cmccArray.Unlock()
	ready := validCMCCOrientation(cmccArray.profile.Orientation)
	var axesSaved []bool
	var indicator []int
	var liveDOA *cmccDirectionEstimate
	if model == "CMCC-SL1" {
		rgb := sl1IndicatorRGB()
		indicator = rgb[:]
		ringFrame = [1][3]int{rgb}
		_, ready = sl1Geometry(cmccArray.profile.Axes)
		for _, axis := range cmccArray.profile.sl1Bearings() {
			axesSaved = append(axesSaved, len(axis) == 6)
		}
		if phase != "muted" && phase != "offline" {
			if angle, ok := cmccArray.directions.direction(time.Now()); ok {
				direction = &angle
			}
		}
	} else if model == "CMCC-S1" && ready && phase != "muted" && phase != "offline" {
		if est, ok := cmccArray.directions.locate(now, arrayMicCount()); ok {
			est.Angle = math.Mod(est.Angle+180+float64(cmccArray.profile.DOAOffsetDeg)+360, 360)
			liveDOA = &est
			if direction == nil {
				angle := est.Angle
				p := est.Proximity
				direction = &angle
				proximity = &p
			}
		}
	}
	wakeWord, wakeBinary := "和苗和苗", "/opt/cmcc-factory-wake/listen"
	wakeEngine := "factory"
	var wakeKeywords map[string]any
	if model == "CMCC-S1" && sherpaWakeActive() {
		wakeEngine = "sherpa-onnx"
		wakeBinary = sherpaWakeDaemonPath
		wakeKeywords = sherpaWakePayload()
		if labels, ok := wakeKeywords["labels"].([]string); ok && len(labels) > 0 {
			wakeWord = strings.Join(labels, " / ")
		} else {
			wakeWord = "Sherpa-ONNX"
		}
	}
	if model == miniModel {
		wakeWord, wakeBinary = "小度小度", miniWakeRoot+"/listen"
		if ready && phase != "offline" && phase != "muted" {
			if angle, ok := cmccArray.directions.direction(time.Now()); ok {
				fromBottom := math.Mod(angle+180, 360)
				direction = &fromBottom
			}
		}
	}
	arrayReady := now.Sub(cmccArray.last) < time.Second
	meter := cmccArray.wakeMeter.current(now, arrayReady, phase)
	echo := arrayReady && cmccArray.referenceReady && phase != "muted" && phase != "offline"
	if model == "CMCC-S1" {
		echo = meter != nil && meter.EchoActive && meter.ReferenceActive
	}
	var micLevels []float64
	if arrayReady && phase != "muted" && phase != "offline" {
		micLevels = make([]float64, arrayMicCount())
		for channel, power := range cmccArray.micPower[:arrayMicCount()] {
			micLevels[channel] = 10 * math.Log10(math.Max(power, 1e-10))
		}
	}
	return map[string]any{
		"phase": phase, "esphomeEnabled": esphome,
		"wakeEngine":       wakeEngine,
		"wakeWord":         wakeWord,
		"wakeAvailable":    exists(wakeBinary),
		"wakeKeywords":     wakeKeywords,
		"echoCancellation": echo,
		"wakeMeter":        meter,
		"arrayReady":       arrayReady,
		"direction":        direction,
		"proximity":        proximity,
		"liveDoa":          liveDOA,
		"lastWakeDoa":      lastWakeDOA,
		"ringLights":       ringFrame,
		"indicatorRGB":     indicator,
		"microphoneMap":    cmccArray.profile.Orientation,
		"microphoneDbfs":   micLevels,
		"orientationReady": ready, "axesSaved": axesSaved,
		"doaOffsetDeg":     cmccArray.profile.DOAOffsetDeg,
		"roomBaseline":     cmccArray.profile.RoomBaseline,
		"coveredCal":       cmccArray.coveredCal,
		"profile":          cmccArray.profile.Room,
	}
}
