// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const cmccRingLEDs = 12

// Zero-based PWM groups, clockwise from the LED immediately to the right of the top microphone.
var s1RingPWMByPosition = [cmccRingLEDs]int{3, 2, 1, 0, 11, 10, 9, 8, 7, 6, 5, 4}

type s1WakeDOARecord struct {
	Keyword   string  `json:"keyword,omitempty"`
	Seq       uint64  `json:"seq,omitempty"`
	At        int64   `json:"at"`
	HasAngle  bool    `json:"hasAngle"`
	Angle     float64 `json:"angle"`
	Proximity float64 `json:"proximity"`
	LevelDbfs float64 `json:"levelDbfs"`
	Coherence float64 `json:"coherence"`
	LitLEDs   int     `json:"litLeds"`
}

var cmccRing struct {
	sync.Mutex
	settings      cmccRingSettings
	volume        int
	volumeUntil   time.Time
	bootAt        time.Time
	bootUntil     time.Time
	voicePhase    string
	direction     *float64
	proximity     float64
	hasProximity  bool
	lastWakeDOA   *s1WakeDOARecord
	wakeSeq       uint64
	wakeSeqInit   bool
	wakeAt        time.Time
	wakeUntil     time.Time
	rejectUntil   time.Time
	display       [cmccRingLEDs][3]int
	initialized   bool
	resetFlashing bool
}

type cmccRingSettings struct {
	Enabled    bool   `json:"enabled"`
	Visualizer bool   `json:"visualizer"`
	Style      string `json:"style"`
	Brightness int    `json:"brightness"`
	Volume     bool   `json:"volume"`
	Boot       bool   `json:"boot"`
	Standby    bool   `json:"standby"`
	Idle       [3]int `json:"idle"`
	Balance    [3]int `json:"balance"`
}

var cmccDefaultRing = cmccRingSettings{
	Enabled: true, Style: "level", Brightness: 100, Volume: true, Boot: true, Standby: true, Balance: [3]int{100, 100, 100}, Idle: [3]int{0, 0, 18},
}
var cmccAnalyzeMusic atomic.Bool

func singleZoneSpeakerLights() bool {
	return model == "CMCC-SL1" || model == miniModel
}

func cmccRingPreferences() cmccRingSettings {
	cmccRing.Lock()
	defer cmccRing.Unlock()
	return cmccRing.settings
}

func loadCMCCRing() {
	defaults := cmccDefaultRing
	switch model {
	case "CMCC-SL1":
		defaults.Idle = [3]int{28, 28, 28}
	case miniModel:
		defaults.Idle = [3]int{0, 0, 150}
	}
	cmccRing.settings = defaults
	if data, err := os.ReadFile(filepath.Join(configDir, "ring.json")); err == nil {
		saved := defaults
		if json.Unmarshal(data, &saved) == nil && saved.valid() {
			cmccRing.settings = saved
		}
	}
	cmccAnalyzeMusic.Store(cmccRing.settings.Enabled && cmccRing.settings.Visualizer)
	if marker, err := os.OpenFile("/run/cmcc-ring-started", os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600); err == nil {
		marker.Close()
		cmccRing.bootAt = time.Now()
		if singleZoneSpeakerLights() {
			cmccRing.bootUntil = cmccRing.bootAt.Add(2400 * time.Millisecond)
		}
	}
}

func finishCMCCStartupPrompt() {
	cmccRing.Lock()
	defer cmccRing.Unlock()
	// Give the playback reference and its meter time to drain.
	cmccRing.bootUntil = time.Now().Add(300 * time.Millisecond)
	if minimum := cmccRing.bootAt.Add(1200 * time.Millisecond); cmccRing.bootUntil.Before(minimum) {
		cmccRing.bootUntil = minimum
	}
}

func (s cmccRingSettings) valid() bool {
	if s.Brightness < 0 || s.Brightness > 100 || (s.Style != "level" && s.Style != "spectrum") {
		return false
	}
	for _, percent := range s.Balance {
		if percent < 0 || percent > 100 {
			return false
		}
	}
	for _, value := range s.Idle {
		if value < 0 || value > 255 {
			return false
		}
	}
	return true
}

// The caller holds cmccRing. Save first so failed writes leave live settings intact.
func saveCMCCRing(next cmccRingSettings) error {
	if !next.valid() {
		return errors.New("invalid light ring setting")
	}
	if next == cmccRing.settings {
		return nil
	}
	data, err := json.Marshal(next)
	if err != nil {
		return err
	}
	if err := saveSetting("ring.json", data); err != nil {
		return err
	}
	cmccRing.settings = next
	cmccAnalyzeMusic.Store(next.Enabled && next.Visualizer)
	if !next.Volume {
		cmccRing.volumeUntil = time.Time{}
	}
	return nil
}

func setCMCCRingSetting(name, value string) error {
	cmccRing.Lock()
	defer cmccRing.Unlock()
	next := cmccRing.settings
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
	case "ring.red", "ring.green", "ring.blue":
		if model != miniModel {
			return errors.New("channel balance unavailable")
		}
		channel := slices.Index([]string{"ring.red", "ring.green", "ring.blue"}, name)
		percent, err := strconv.Atoi(value)
		if err != nil || percent < 0 || percent > 100 {
			return errors.New("channel balance must be 0–100")
		}
		next.Balance[channel] = percent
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
	return saveCMCCRing(next)
}

func ringChannel(light, color int) string {
	// Each consecutive triple is wired red, green, blue on the S1 board.
	if singleZoneSpeakerLights() {
		return "/sys/class/leds/" + [...]string{"red", "green", "blue"}[color] + "/brightness"
	}
	return fmt.Sprintf("/sys/class/leds/ring:channel-%02d/brightness", light*3+color+1)
}

func ringColor() []int {
	cmccRing.Lock()
	defer cmccRing.Unlock()
	if _, err := os.Stat(ringChannel(0, 0)); err != nil {
		return nil
	}
	return append([]int(nil), cmccRing.settings.Idle[:]...)
}

func cmccRingLights() [cmccRingLEDs][3]int {
	cmccRing.Lock()
	defer cmccRing.Unlock()
	return s1RingLightsByPosition(cmccRing.display)
}

func speakerRingFrame() any {
	switch model {
	case "CMCC-SL1":
		return [1][3]int{sl1IndicatorRGB()}
	case miniModel:
		cmccRing.Lock()
		defer cmccRing.Unlock()
		return [1][3]int{cmccRing.display[0]}
	default:
		return cmccRingLights()
	}
}

func s1RingLightsByPosition(pwmFrame [cmccRingLEDs][3]int) (frame [cmccRingLEDs][3]int) {
	for position, group := range s1RingPWMByPosition {
		frame[position] = pwmFrame[group]
	}
	return frame
}

func setRingColor(rgb []int) error {
	if len(rgb) != 3 {
		return errors.New("RGB required")
	}
	cmccRing.Lock()
	defer cmccRing.Unlock()
	next := cmccRing.settings
	next.Idle = [3]int(rgb)
	return saveCMCCRing(next)
}

func cmccVolumeLights(count int) [cmccRingLEDs][3]int {
	const firstLight = 10 // LED 11 in hardware channel order.
	var lights [cmccRingLEDs][3]int
	for position := 0; position < count; position++ {
		lights[(firstLight+position)%len(lights)] = [3]int{64, 24, 0}
	}
	return lights
}

func writeS1Lights(lights [cmccRingLEDs][3]int) error {
	var err error
	count := len(lights)
	if singleZoneSpeakerLights() {
		count = 1
	}
	for light, colorValues := range lights[:count] {
		for color, value := range colorValues {
			if cmccRing.initialized && value == cmccRing.display[light][color] {
				continue
			}
			if writeErr := os.WriteFile(ringChannel(light, color), []byte(strconv.Itoa(value)), 0); writeErr != nil {
				err = errors.Join(err, writeErr)
			} else {
				cmccRing.display[light][color] = value
			}
		}
	}
	if err == nil {
		cmccRing.initialized = true
	}
	return err
}

func cmccVoiceLights(rgb [3]int, direction *float64) [cmccRingLEDs][3]int {
	var lights [cmccRingLEDs][3]int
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

func s1CountLitLEDs(frame [cmccRingLEDs][3]int) int {
	n := 0
	for _, rgb := range frame {
		if rgb[0] > 0 || rgb[1] > 0 || rgb[2] > 0 {
			n++
		}
	}
	return n
}

// s1WakeDirectionLights renders a directional arc whose angular width encodes
// speaker proximity (wide when near, capped strictly at <= 5 LEDs on the 12-LED
// ring, narrow when far) with rapid exponential brightness decay outward from
// the core direction.
func s1WakeDirectionLights(rgb [3]int, direction *float64, proximity, fade float64) [cmccRingLEDs][3]int {
	fade = clamp01(fade)
	p := clamp01(proximity)
	var lights [cmccRingLEDs][3]int
	if direction == nil {
		for i := range lights {
			for ch, v := range rgb {
				lights[i][ch] = int(math.Round(float64(v) * fade))
			}
		}
		return lights
	}
	maxChan := float64(max(rgb[0], max(rgb[1], rgb[2])))
	if maxChan <= 0 || fade <= 0 {
		return lights
	}
	const (
		minHalfWidth = 28.0
		maxHalfWidth = 74.5
		decayK       = 3.4
		baseScale    = 3.0
	)
	halfWidth := minHalfWidth + p*(maxHalfWidth-minHalfWidth)
	expFloor := math.Exp(-decayK)
	expSpan := 1.0 - expFloor

	var raw [cmccRingLEDs]float64
	peak := 0.0
	for i := range lights {
		ledAngle := 15.0 + float64(i)*30.0
		delta := math.Abs(math.Remainder(ledAngle-(*direction+180), 360))
		if delta >= halfWidth {
			continue
		}
		u := delta / halfWidth
		w := (math.Exp(-decayK*u) - expFloor) / expSpan
		raw[i] = w
		if w > peak {
			peak = w
		}
	}
	if peak <= 0 {
		return lights
	}
	for i, w := range raw {
		if w <= 0 {
			continue
		}
		falloff := w / peak
		core := math.Pow(falloff, 3.5)
		white := 0.95 * maxChan * core
		lights[i] = [3]int{
			min(255, int(math.Round((float64(rgb[0])*baseScale*falloff+white)*fade))),
			min(255, int(math.Round((float64(rgb[1])*baseScale*falloff+white)*fade))),
			min(255, int(math.Round((float64(rgb[2])*baseScale*falloff+white)*fade))),
		}
	}
	return lights
}

func s1RingLightsByPWM(frame [cmccRingLEDs][3]int) (pwmFrame [cmccRingLEDs][3]int) {
	for position, group := range s1RingPWMByPosition {
		pwmFrame[group] = frame[position]
	}
	return pwmFrame
}

func showCMCCVolumeRing(step int) {
	cmccRing.Lock()
	defer cmccRing.Unlock()
	if cmccRing.voicePhase != "" || !cmccRing.settings.Volume {
		return
	}
	cmccRing.volume = step
	cmccRing.volumeUntil = time.Now().Add(2 * time.Second)
}

func flashCMCCRejectRing() {
	cmccRing.Lock()
	cmccRing.wakeUntil = time.Time{}
	cmccRing.rejectUntil = time.Now().Add(700 * time.Millisecond)
	cmccRing.Unlock()
}

// The SL1 panel publishes the effective master percentage for every receiver
// and the keys. Its twelve key positions use the factory gain percentages.
func sl1LightStep(percent int) int {
	if percent == 0 {
		return 0
	}
	best := 0
	for i, level := range cmccGainSteps {
		if math.Abs(float64(level-percent)) < math.Abs(float64(cmccGainSteps[best]-percent)) {
			best = i
		}
	}
	return best + 1
}

func flashMiniFactoryReset() {
	const interval = 100 * time.Millisecond
	var dark, red [cmccRingLEDs][3]int
	red[0] = [3]int{255, 0, 0}

	cmccRing.Lock()
	cmccRing.resetFlashing = true
	cmccRing.Unlock()

	// Start with a dark interval so four pulses are visible even when
	// standby was already set to red. Use the hardware brightness.
	frames := [9][cmccRingLEDs][3]int{dark, red, dark, red, dark, red, dark, red, dark}
	for _, frame := range frames {
		cmccRing.Lock()
		err := writeS1Lights(frame)
		cmccRing.Unlock()
		if err != nil {
			log.Printf("MINI S1I factory reset light: %v", err)
		}
		time.Sleep(interval)
	}
}

func followSpeakerLights() {
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	bootRGB, muteRGB := [3]int{0, 0, 32}, [3]int{48, 0, 0}
	listenRGB, thinkRGB, speakRGB := [3]int{0, 52, 64}, [3]int{26, 0, 52}, [3]int{0, 30, 64}
	if model == miniModel {
		// Boot, mute and speech use the factory palette. Green marks a local wake.
		bootRGB, muteRGB = [3]int{150, 150, 150}, [3]int{255, 0, 153}
		listenRGB = [3]int{0, 200, 0}
		thinkRGB, speakRGB = [3]int{51, 153, 204}, [3]int{51, 153, 204}
	}
	var lastError time.Time
	lastPercent := -1
	for now := range ticker.C {
		phase := cmccVoicePhase()
		audio, _ := cmccSnapshot()
		if model == "CMCC-SL1" {
			value, _, _ := strings.Cut(read("/run/cmcc-speaker.state"), " ")
			if percent, err := strconv.Atoi(value); err == nil {
				if lastPercent >= 0 && percent != lastPercent {
					showCMCCVolumeRing(sl1LightStep(percent))
				}
				lastPercent = percent
			}
			audio.MediaMuted = lastPercent == 0
			audio.MicMuted = exists("/run/cmcc-mic-muted")
		}
		if audio.MicMuted {
			phase = ""
		}
		var wakeStatus *sherpaDaemonStatus
		var loc *cmccDirectionEstimate
		var dbgRecent, dbgValid, dbgVoiced int
		var dbgPeakDbfs float64
		if !singleZoneSpeakerLights() && !audio.MicMuted {
			if model == "CMCC-S1" && sherpaWakeActive() {
				wakeStatus = readDaemonStatus()
			}
			if phase == "listening" || wakeStatus != nil {
				loc = cmccRecentVoiceLocation(now)
				if loc == nil && wakeStatus != nil {
					dbgRecent, dbgValid, dbgVoiced, dbgPeakDbfs = cmccDirectionDebugStats(now)
				}
			}
		}
		var rgb [3]int
		switch phase {
		case "listening":
			rgb = listenRGB
		case "thinking":
			rgb = thinkRGB
		case "speaking":
			rgb = speakRGB
			if sharedVoiceBoard() && exists("/run/cmcc-ha/quiet") {
				rgb = [3]int{0, 5, 10}
			}
		default:
			phase = ""
		}
		cmccRing.Lock()
		if cmccRing.resetFlashing {
			cmccRing.Unlock()
			continue
		}
		if wakeStatus != nil {
			if !cmccRing.wakeSeqInit {
				cmccRing.wakeSeq = wakeStatus.MatchSeq
				cmccRing.wakeSeqInit = true
			} else if wakeStatus.MatchSeq < cmccRing.wakeSeq {
				cmccRing.wakeSeq = wakeStatus.MatchSeq
			} else if wakeStatus.MatchSeq > cmccRing.wakeSeq {
				cmccRing.wakeSeq = wakeStatus.MatchSeq
				if !audio.MicMuted {
					applyWakeGlow := func(at time.Time, kw string, seq uint64, l *cmccDirectionEstimate, dRecent, dValid, dVoiced int, dPeak float64) {
						cmccRing.wakeAt = at
						cmccRing.wakeUntil = time.Now().Add(3200 * time.Millisecond)
						cmccRing.volumeUntil = time.Time{}
						cmccRing.direction = nil
						cmccRing.hasProximity = false
						rec := s1WakeDOARecord{
							Keyword: kw,
							Seq:     seq,
							At:      at.Unix(),
						}
						if l != nil {
							angle := l.Angle
							cmccRing.direction = &angle
							cmccRing.proximity = l.Proximity
							cmccRing.hasProximity = true
							rec.HasAngle = true
							rec.Angle = l.Angle
							rec.Proximity = l.Proximity
							rec.LevelDbfs = l.LevelDbfs
							rec.Coherence = l.Coherence
							rec.LitLEDs = s1CountLitLEDs(s1WakeDirectionLights(listenRGB, &angle, l.Proximity, 1.0))
							log.Printf("S1 wake DOA: keyword=%s seq=%d angle=%.0f prox=%.2f dbfs=%.1f coh=%.2f leds=%d",
								kw, seq, l.Angle, l.Proximity, l.LevelDbfs, l.Coherence, rec.LitLEDs)
						} else {
							log.Printf("S1 wake DOA: keyword=%s seq=%d awaiting direction (recent=%d valid=%d voiced=%d peak=%.1f dBFS)",
								kw, seq, dRecent, dValid, dVoiced, dPeak)
						}
						cmccRing.lastWakeDOA = &rec
					}
					if model == "CMCC-S1" && voicePrint.isCapturing() {
						// Suppress normal wake glow while enrolling or testing voiceprint.
					} else if model == "CMCC-S1" && voicePrint.hasActivePolicy() {
						seq := wakeStatus.MatchSeq
						kw := wakeStatus.LastMatch
						var locCopy *cmccDirectionEstimate
						if loc != nil {
							c := *loc
							locCopy = &c
						}
						atCopy := now
						rCopy, vCopy, voCopy, pCopy := dbgRecent, dbgValid, dbgVoiced, dbgPeakDbfs
						go func() {
							verdict := voicePrint.VerifyWakeOnce(seq, 2, "wake-gate")
							if !verdict.Allowed {
								log.Printf("S1 wake blocked by voiceprint: keyword=%s seq=%d score=%.3f ms=%d reason=%s",
									kw, seq, verdict.Score, verdict.LatencyMs, verdict.Reason)
								voicePrint.TriggerRejectFeedbackForSeq(seq)
								return
							}
							log.Printf("S1 wake allowed by voiceprint: keyword=%s seq=%d member=%q matched=%v score=%.3f ms=%d",
								kw, seq, verdict.MemberName, verdict.Matched, verdict.Score, verdict.LatencyMs)
							cmccRing.Lock()
							if cmccRing.wakeSeq == seq {
								applyWakeGlow(atCopy, kw, seq, locCopy, rCopy, vCopy, voCopy, pCopy)
							}
							cmccRing.Unlock()
						}()
					} else {
						applyWakeGlow(now, wakeStatus.LastMatch, wakeStatus.MatchSeq, loc, dbgRecent, dbgValid, dbgVoiced, dbgPeakDbfs)
					}
				}
			}
		}
		if audio.MicMuted {
			cmccRing.wakeUntil = time.Time{}
		}
		if !audio.MicMuted && !cmccRing.wakeUntil.IsZero() && now.Before(cmccRing.wakeUntil) &&
			cmccRing.direction == nil && now.Sub(cmccRing.wakeAt) < 350*time.Millisecond && loc != nil {
			angle := loc.Angle
			cmccRing.direction = &angle
			cmccRing.proximity = loc.Proximity
			cmccRing.hasProximity = true
			if cmccRing.lastWakeDOA != nil {
				rec := *cmccRing.lastWakeDOA
				rec.HasAngle = true
				rec.Angle = loc.Angle
				rec.Proximity = loc.Proximity
				rec.LevelDbfs = loc.LevelDbfs
				rec.Coherence = loc.Coherence
				rec.LitLEDs = s1CountLitLEDs(s1WakeDirectionLights(listenRGB, &angle, loc.Proximity, 1.0))
				cmccRing.lastWakeDOA = &rec
			}
			log.Printf("S1 wake DOA (late): angle=%.0f prox=%.2f dbfs=%.1f coh=%.2f",
				loc.Angle, loc.Proximity, loc.LevelDbfs, loc.Coherence)
		}
		phaseChanged := phase != cmccRing.voicePhase
		if phaseChanged && phase == "" {
			cmccRing.wakeUntil = time.Time{}
		}
		if phase == "" || (phaseChanged && phase == "listening" && (cmccRing.wakeAt.IsZero() || now.Sub(cmccRing.wakeAt) > 1200*time.Millisecond)) {
			if phase != "" || cmccRing.wakeUntil.IsZero() || !now.Before(cmccRing.wakeUntil) {
				cmccRing.direction = nil
				cmccRing.hasProximity = false
			}
		}
		if phase == "listening" && cmccRing.direction == nil && loc != nil && !singleZoneSpeakerLights() {
			angle := loc.Angle
			cmccRing.direction = &angle
			cmccRing.proximity = loc.Proximity
			cmccRing.hasProximity = true
			if cmccRing.lastWakeDOA == nil || now.Unix()-cmccRing.lastWakeDOA.At > 2 {
				rec := s1WakeDOARecord{
					At:        now.Unix(),
					HasAngle:  true,
					Angle:     loc.Angle,
					Proximity: loc.Proximity,
					LevelDbfs: loc.LevelDbfs,
					Coherence: loc.Coherence,
					LitLEDs:   s1CountLitLEDs(s1WakeDirectionLights(listenRGB, &angle, loc.Proximity, 1.0)),
				}
				cmccRing.lastWakeDOA = &rec
			}
		}
		if phaseChanged && phase != "" {
			cmccRing.volumeUntil = time.Time{}
		}
		cmccRing.voicePhase = phase
		prefs := cmccRing.settings
		playing := cmccReceiverPlaying.Load() || now.UnixNano() < cmccHAMediaUntil.Load()
		var lights [cmccRingLEDs][3]int
		switch {
		case !prefs.Enabled:
		case !cmccRing.bootAt.IsZero() && (cmccRing.bootUntil.IsZero() || now.Before(cmccRing.bootUntil)):
			if prefs.Boot && singleZoneSpeakerLights() {
				if now.Sub(cmccRing.bootAt)/(400*time.Millisecond)%2 == 0 {
					lights[0] = bootRGB
				}
			} else if prefs.Boot {
				var frame [cmccRingLEDs][3]int
				position := int(now.Sub(cmccRing.bootAt)/(60*time.Millisecond)) % cmccRingLEDs
				frame[position] = [3]int{0, 24, 64}
				frame[(position+cmccRingLEDs-1)%cmccRingLEDs] = [3]int{0, 8, 22}
				lights = s1RingLightsByPWM(frame)
			} else if prefs.Standby && !playing {
				lights = cmccVoiceLights(prefs.Idle, nil)
			}
		case now.Before(cmccRing.rejectUntil):
			rem := cmccRing.rejectUntil.Sub(now)
			pulse := math.Abs(math.Sin(float64(rem) / float64(175*time.Millisecond) * math.Pi))
			lights = cmccVoiceLights([3]int{int(math.Round(96 * pulse)), 0, 0}, nil)
		case phase != "":
			if !singleZoneSpeakerLights() && cmccRing.direction != nil {
				prox := 0.5
				if cmccRing.hasProximity {
					prox = cmccRing.proximity
				}
				lights = s1RingLightsByPWM(s1WakeDirectionLights(rgb, cmccRing.direction, prox, 1.0))
			} else {
				lights = s1RingLightsByPWM(cmccVoiceLights(rgb, cmccRing.direction))
			}
		case !singleZoneSpeakerLights() && !audio.MicMuted && !cmccRing.wakeUntil.IsZero() && now.Before(cmccRing.wakeUntil):
			fade := 1.0
			if rem := cmccRing.wakeUntil.Sub(now); rem < 800*time.Millisecond {
				fade = float64(rem) / float64(800*time.Millisecond)
			}
			prox := 0.5
			if cmccRing.hasProximity {
				prox = cmccRing.proximity
			}
			lights = s1RingLightsByPWM(s1WakeDirectionLights(listenRGB, cmccRing.direction, prox, fade))
		case now.Before(cmccRing.volumeUntil):
			if model == miniModel {
				// Keep the common orange hue, using the full single-zone PWM range.
				step := cmccRing.volume
				lights[0] = [3]int{(255*step + 6) / 12, (96*step + 6) / 12, 0}
			} else if singleZoneSpeakerLights() {
				lights[0] = [3]int{8 * cmccRing.volume, 3 * cmccRing.volume, 0}
			} else {
				lights = cmccVolumeLights(cmccRing.volume)
			}
		case audio.MicMuted:
			lights = cmccVoiceLights(muteRGB, nil)
		case !playing && sharedVoiceBoard() && exists("/run/cmcc-ha/night"):
			lights = cmccVoiceLights([3]int{32, 12, 3}, nil)
		default:
			lights = cmccIdleOrMusicLights(now, prefs, playing, audio.MediaMuted)
		}
		for i := range lights {
			for channel, value := range lights[i] {
				if model == miniModel {
					lights[i][channel] = (value*prefs.Brightness*prefs.Balance[channel] + 5000) / 10000
				} else {
					lights[i][channel] = (value*prefs.Brightness + 50) / 100
				}
			}
		}
		if err := writeS1Lights(lights); err != nil && now.Sub(lastError) > 5*time.Second {
			log.Printf("CMCC light ring: %v", err)
			lastError = now
		}
		cmccRing.Unlock()
	}
}

func toggleReceiverPlayback() {
	local := currentMusic()
	if local.State == "playing" || local.State == "loading" {
		_ = controlMusic("pause", 0)
		return
	}
	states := mediaStatus()
	for _, status := range []struct{ state, action string }{{"playing", "Pause"}, {"paused", "Play"}} {
		if status.state == "paused" && local.State == "paused" {
			_ = controlMusic("resume", 0)
			return
		}
		for _, name := range []string{"airplay", "dlna", "bluetooth"} {
			if states[name].State == status.state {
				if err := remotePlayback(name, status.action); err != nil {
					log.Printf("CMCC play/pause: %v", err)
				}
				return
			}
		}
	}
}
