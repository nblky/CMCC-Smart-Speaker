// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const s1EQControl = "name=CMCC Speaker EQ Coefficients"
const s1EQFile = "cmcc-s1-speaker-eq.json"
const s1EQBandCount = len(s1EQBands)
const s1EQEnabled = 1
const s1EQCustom = 2
const s1EQMaxGain = 150 // Tenths of a dB, in either direction.

// Peak gains in tenths of a dB and byte-exact 48 kHz NTP8810 words, in the
// codec control order. The factory high-pass and protection stay in the codec.
var s1EQBands = [...]struct {
	hz    int
	gain  int
	words string
}{
	{40, 20, "11000fd611ff84c8107eebaf117f84c810ff0b5c"},
	{1059, -33, "107dca9111f69fa610743bc111769fa610f20653"},
	{2100, 20, "1102976c11e31f711052c85111631f7110d7f728"},
	{3587, 55, "1114de2e11ba2ce60f6f9a89113a2ce610a189a2"},
	{4400, -40, "1076cc8c11c1ca351057563b1141ca3510ce22c7"},
	{6500, 10, "1102789d118e1607102a0c75110e160710aefdb0"},
}

type s1EQSettings struct {
	Mode  int                `json:"mode"`
	Gains [s1EQBandCount]int `json:"gains"`
}

type s1SpeakerTuning struct {
	EQMode int                          `json:"eqMode"`
	PEQ    [s1EQBandCount]float64       `json:"peq"`
	Bands  [s1EQBandCount]s1SpeakerBand `json:"bands"`
}

type s1SpeakerBand struct {
	Slot int     `json:"slot"`
	Hz   int     `json:"hz"`
	DB   float64 `json:"db"`
}

var s1EQ s1EQSettings // guarded by speakerMu
var s1EQAvailable bool

func s1FactoryEQ() s1EQSettings {
	settings := s1EQSettings{Mode: s1EQEnabled}
	for i, band := range s1EQBands {
		settings.Gains[i] = band.gain
	}
	return settings
}

func s1DecodeEQ(word []byte) float64 {
	fraction := int(word[1]&127)<<16 | int(word[2])<<8 | int(word[3])
	result := math.Ldexp(1+float64(fraction)/(1<<23), int(word[0])-17)
	if word[1]&128 != 0 {
		return -result
	}
	return result
}

func s1EncodeEQ(value float64) [4]byte {
	if value == 0 {
		return [4]byte{0x20}
	}
	mantissa, exponent := math.Frexp(math.Abs(value))
	fraction := int(math.Round((2*mantissa - 1) * (1 << 23)))
	if fraction == 1<<23 {
		fraction = 0
		exponent++
	}
	packed := [4]byte{byte(exponent + 16), byte(fraction >> 16), byte(fraction >> 8), byte(fraction)}
	if value < 0 {
		packed[1] |= 128
	}
	return packed
}

func (s s1EQSettings) coefficients() []byte {
	coefficients := make([]byte, 0, s1EQBandCount*20)
	for i, band := range s1EQBands {
		words, _ := hex.DecodeString(band.words)
		gain := band.gain
		if s.Mode&s1EQEnabled == 0 {
			gain = 0
		} else if s.Mode&s1EQCustom != 0 {
			gain = s.Gains[i]
		}
		if gain != band.gain {
			// Recover the peaking filter's alpha and cosine from its original
			// normalized denominator. This holds center and Q as gain changes.
			factoryAmplitude := math.Pow(10, float64(band.gain)/400)
			factoryA2 := s1DecodeEQ(words[16:20])
			factoryAlphaOverA := (1 + factoryA2) / (1 - factoryA2)
			alpha := factoryAlphaOverA * factoryAmplitude
			twiceCosine := s1DecodeEQ(words[12:16]) * (1 + factoryAlphaOverA)
			amplitude := math.Pow(10, float64(gain)/400)
			a0 := 1 + alpha/amplitude
			for j, coefficient := range [...]float64{
				(1 + alpha*amplitude) / a0,
				-twiceCosine / a0,
				(1 - alpha*amplitude) / a0,
				twiceCosine / a0,
				(alpha/amplitude - 1) / a0,
			} {
				word := s1EncodeEQ(coefficient)
				copy(words[j*4:], word[:])
			}
		}
		coefficients = append(coefficients, words...)
	}
	return coefficients
}

func applyS1EQ(settings s1EQSettings) error {
	coefficients := settings.coefficients()
	values := make([]string, len(coefficients))
	for i, coefficient := range coefficients {
		values[i] = strconv.Itoa(int(coefficient))
	}
	_, err := command(3, "amixer", "-q", "-D", "hw:CMCCS1", "cset", s1EQControl, strings.Join(values, ","))
	return err
}

func loadS1EQ() {
	if _, err := command(2, "amixer", "-D", "hw:CMCCS1", "cget", s1EQControl); err != nil {
		log.Printf("S1 speaker EQ unavailable: %v", err)
		return
	}
	s1EQAvailable = true
	s1EQ = s1FactoryEQ()
	if exists(userEQPlugin) {
		// These firmware versions keep the codec at the stock tuning.
		if err := applyS1EQ(s1EQ); err != nil {
			log.Printf("S1 factory EQ: %v", err)
			s1EQAvailable = false
		}
		return
	}
	if data, err := os.ReadFile(filepath.Join(configDir, s1EQFile)); err == nil {
		var saved s1EQSettings
		if json.Unmarshal(data, &saved) == nil && saved.valid() {
			if err := applyS1EQ(saved); err != nil {
				log.Printf("S1 speaker EQ settings: %v", err)
			} else {
				s1EQ = saved
			}
		}
	}
}

func (s s1EQSettings) valid() bool {
	if s.Mode < 0 || s.Mode > s1EQEnabled|s1EQCustom {
		return false
	}
	for _, gain := range s.Gains {
		if gain < -s1EQMaxGain || gain > s1EQMaxGain {
			return false
		}
	}
	return true
}

func (s s1EQSettings) display() s1SpeakerTuning {
	tuning := s1SpeakerTuning{EQMode: s.Mode}
	for i, band := range s1EQBands {
		tuning.PEQ[i] = float64(s.Gains[i]-band.gain) / 10
		tuning.Bands[i] = s1SpeakerBand{Slot: i + 1, Hz: band.hz, DB: float64(band.gain) / 10}
	}
	return tuning
}

func currentS1EQ() *s1SpeakerTuning {
	if !s1EQAvailable {
		return nil
	}
	speakerMu.Lock()
	defer speakerMu.Unlock()
	state := s1EQ.display()
	return &state
}

func setS1EQ(name string, value int) (s1SpeakerTuning, error) {
	speakerMu.Lock()
	defer speakerMu.Unlock()
	if !s1EQAvailable {
		return s1SpeakerTuning{}, fmt.Errorf("speaker EQ unavailable")
	}
	next := s1EQ
	switch {
	case name == "factory" && value == 0:
		next = s1FactoryEQ()
	case name == "enabled" && (value == 0 || value == 1):
		next.Mode = next.Mode&s1EQCustom | value
	case name == "profile" && (value == 0 || value == 1):
		next.Mode = next.Mode&s1EQEnabled | value*s1EQCustom
	case strings.HasPrefix(name, "gain"):
		band, err := strconv.Atoi(strings.TrimPrefix(name, "gain"))
		if err != nil || band < 1 || band > len(next.Gains) {
			return s1EQ.display(), fmt.Errorf("invalid speaker EQ band")
		}
		next.Gains[band-1] = value
		next.Mode |= s1EQCustom
	default:
		return s1EQ.display(), fmt.Errorf("invalid speaker EQ command")
	}
	if !next.valid() {
		return s1EQ.display(), fmt.Errorf("speaker EQ gain must be between −%d and +%d dB", s1EQMaxGain/10, s1EQMaxGain/10)
	}
	if next != s1EQ {
		if err := applyS1EQ(next); err != nil {
			return s1EQ.display(), fmt.Errorf("applying speaker EQ: %w", err)
		}
		data, _ := json.Marshal(next)
		if err := saveSetting(s1EQFile, data); err != nil {
			if rollback := applyS1EQ(s1EQ); rollback != nil {
				return s1EQ.display(), fmt.Errorf("saving speaker EQ: %v, rollback: %w", err, rollback)
			}
			return s1EQ.display(), err
		}
		s1EQ = next
	}
	return s1EQ.display(), nil
}
