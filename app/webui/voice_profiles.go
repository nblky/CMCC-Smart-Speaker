// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"sort"
	"time"
)

const voiceFile = "hemiao-voice-v1.json"

type voiceVector [192]float32
type voiceProfiles struct {
	Revision uint64
	Slots    [8]voiceVector
}

func (v voiceVector) dot(w voiceVector) float64 {
	var sum float64
	for i, x := range v {
		sum += float64(x) * float64(w[i])
	}
	return sum
}

func (v *voiceVector) normalize() bool {
	norm := math.Sqrt(v.dot(*v))
	if norm < 1e-7 || math.IsInf(norm, 0) || math.IsNaN(norm) {
		return false
	}
	for i := range v {
		v[i] = float32(float64(v[i]) / norm)
	}
	return true
}

func (p voiceProfiles) identify(v voiceVector) string {
	best, second, slot := 0., 0., 0
	for i, t := range p.Slots {
		score := t.dot(v)
		if score > best {
			second, best, slot = best, score, i+1
		} else if score > second {
			second = score
		}
	}
	// Conservative starting thresholds, not an authentication decision.
	if best < .86 || best-second < .08 {
		return "未知"
	}
	return fmt.Sprintf("成员%d", slot)
}

func (p voiceProfiles) count() int {
	n := 0
	for _, v := range p.Slots {
		if v != (voiceVector{}) {
			n++
		}
	}
	return n
}

func loadVoiceProfiles() (voiceProfiles, error) {
	var p voiceProfiles
	data, err := os.ReadFile(configDir + "/" + voiceFile)
	if os.IsNotExist(err) {
		return p, nil
	}
	if err != nil {
		return p, err
	}
	if err = json.Unmarshal(data, &p); err != nil {
		return voiceProfiles{}, err
	}
	for _, v := range p.Slots {
		if v != (voiceVector{}) && math.Abs(v.dot(v)-1) > .001 {
			return voiceProfiles{}, errors.New("bad speaker template")
		}
	}
	return p, nil
}

func storeVoiceProfiles(p voiceProfiles) error {
	b, err := json.Marshal(p)
	if err != nil {
		return err
	}
	return saveSetting(voiceFile, b)
}

// 20 ms frame energy percentiles, with clipping penalty. Loudness alone
// tends to select the speaker nearest the music rather than the talker.
func wakeQuality(pcm []byte) (int, bool) {
	if len(pcm) < 16000 || len(pcm) > 51200 || len(pcm)%2 != 0 {
		return -10000, false
	}
	levels := make([]float64, 0, len(pcm)/640)
	clips, active := 0, 0
	for len(pcm) >= 640 {
		var power float64
		for i := 0; i < 640; i += 2 {
			x := float64(int16(binary.LittleEndian.Uint16(pcm[i:])))
			if math.Abs(x) > 32500 {
				clips++
			}
			power += x * x
		}
		rms := math.Sqrt(power / 320)
		if rms > 90 {
			active++
		}
		levels = append(levels, rms)
		pcm = pcm[640:]
	}
	sort.Float64s(levels)
	floor, peak := math.Max(40, levels[len(levels)/10]), levels[9*len(levels)/10]
	score := 200*math.Log10((peak+1)/floor) + 60*math.Log10(peak+1) - float64(clips)/3
	return int(score), active >= 15 && peak > 120 && clips < len(levels)*5
}

type voiceEnrollment struct {
	slot     int
	remove   bool
	deadline time.Time
	lease    string
	samples  []voiceVector
}

func (e *voiceEnrollment) add(v voiceVector) (voiceVector, bool) {
	for _, prev := range e.samples {
		if v.dot(prev) < .75 {
			return voiceVector{}, false
		}
	}
	e.samples = append(e.samples, v)
	if len(e.samples) != 3 {
		return voiceVector{}, true
	}
	var mean voiceVector
	for _, sample := range e.samples {
		for j, x := range sample {
			mean[j] += x
		}
	}
	ok := mean.normalize()
	return mean, ok
}
