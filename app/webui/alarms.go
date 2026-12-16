// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"log"
	"math"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sync"
	"time"
)

// Wall-clock alarms survive a reboot. The countdown uses Go's monotonic clock,
// so NTP adjustments (including an initial jump from 1970) cannot change it.
const alarmFile = "alarms.json"

type alarmEntry struct {
	At     string `json:"at"`
	Repeat string `json:"repeat"`
	Date   string `json:"date,omitempty"`
	Last   string `json:"last,omitempty"`
}
type alarmSettings struct {
	Offset  int          `json:"offset"` // minutes east of UTC
	Volume  int          `json:"volume"`
	Entries []alarmEntry `json:"entries"`
}
type alarmClock struct {
	sync.Mutex
	settings   alarmSettings
	timer      time.Time
	cancel     context.CancelFunc
	ringing    string
	generation uint64
}

var speakerClock = alarmClock{settings: alarmSettings{Offset: 480, Volume: 40}}

func (s alarmSettings) local(now time.Time) time.Time { return now.In(time.FixedZone("", s.Offset*60)) }
func (a alarmEntry) valid() bool {
	t, err := time.Parse("15:04", a.At)
	if err != nil || t.Format("15:04") != a.At {
		return false
	}
	switch a.Repeat {
	case "once", "daily", "weekdays", "weekend":
		return true
	}
	return false
}
func (s alarmSettings) valid() bool {
	if s.Offset < -720 || s.Offset > 840 || s.Offset%15 != 0 || s.Volume < 1 || s.Volume > 100 || len(s.Entries) > 12 {
		return false
	}
	for _, a := range s.Entries {
		if !a.valid() {
			return false
		}
	}
	return true
}
func clockReady(now time.Time) bool { return now.Year() >= 2025 }
func (a alarmEntry) next(local time.Time) time.Time {
	if !clockReady(local) {
		return time.Time{}
	}
	hm, _ := time.Parse("15:04", a.At)
	day := time.Date(local.Year(), local.Month(), local.Day(), hm.Hour(), hm.Minute(), 0, 0, local.Location())
	for i := 0; i < 8; i++ {
		candidate := day.AddDate(0, 0, i)
		date := candidate.Format(time.DateOnly)
		weekend := candidate.Weekday() == time.Saturday || candidate.Weekday() == time.Sunday
		if candidate.Before(local) || date == a.Last || a.Repeat == "once" && a.Date != "" && date != a.Date || a.Repeat == "weekdays" && weekend || a.Repeat == "weekend" && !weekend {
			continue
		}
		return candidate
	}
	return time.Time{}
}
func (c *alarmClock) view(now time.Time) map[string]any {
	c.Lock()
	defer c.Unlock()
	local := c.settings.local(now)
	var next time.Time
	for _, a := range c.settings.Entries {
		if t := a.next(local); !t.IsZero() && (next.IsZero() || t.Before(next)) {
			next = t
		}
	}
	label := ""
	if !next.IsZero() {
		label = next.Format("15:04")
	}
	seconds := 0
	first := false
	if !c.timer.IsZero() {
		seconds = max(1, int(math.Ceil(c.timer.Sub(now).Seconds())))
		first = next.IsZero() || c.timer.Before(next)
	}
	return map[string]any{"settings": alarmSettings{c.settings.Offset, c.settings.Volume, slices.Clone(c.settings.Entries)}, "clockReady": clockReady(local), "clock": local.Format("15:04"), "next": label, "seconds": seconds, "timerFirst": first, "ringing": c.ringing}
}
func (c *alarmClock) save(s alarmSettings) error {
	data, err := json.Marshal(s)
	if err == nil {
		err = saveSetting(alarmFile, data)
	}
	return err
}
func (c *alarmClock) silence() bool {
	c.Lock()
	defer c.Unlock()
	if c.cancel == nil {
		return false
	}
	c.cancel()
	c.cancel = nil
	c.ringing = ""
	return true
}

type alarmCommand struct {
	Action  string `json:"action"`
	At      string `json:"at"`
	Repeat  string `json:"repeat"`
	Seconds int    `json:"seconds"`
	Offset  int    `json:"offset"`
	Volume  int    `json:"volume"`
}

func (c *alarmClock) change(cmd alarmCommand, now time.Time) error {
	if cmd.Action == "stop" {
		c.silence()
		return nil
	}
	c.Lock()
	defer c.Unlock()
	s := c.settings
	s.Entries = slices.Clone(s.Entries)
	switch cmd.Action {
	case "timer":
		if cmd.Seconds < 1 || cmd.Seconds > 86400 {
			return errors.New("invalid countdown")
		}
		c.timer = now.Add(time.Duration(cmd.Seconds) * time.Second)
		return nil
	case "cancel":
		c.timer = time.Time{}
		return nil
	case "add":
		a := alarmEntry{At: cmd.At, Repeat: cmd.Repeat}
		if !a.valid() {
			return errors.New("invalid alarm")
		}
		for _, existing := range s.Entries {
			if existing.At == a.At && existing.Repeat == a.Repeat {
				return errors.New("duplicate alarm")
			}
		}
		if t := a.next(s.local(now)); a.Repeat == "once" && !t.IsZero() {
			a.Date = t.Format(time.DateOnly)
		}
		s.Entries = append(s.Entries, a)
	case "delete":
		s.Entries = slices.DeleteFunc(s.Entries, func(a alarmEntry) bool { return a.At == cmd.At && a.Repeat == cmd.Repeat })
	case "settings":
		s.Offset = cmd.Offset
		s.Volume = cmd.Volume
		if s.Offset != c.settings.Offset {
			for i := range s.Entries {
				s.Entries[i].Date = ""
				s.Entries[i].Last = ""
			}
		}
	default:
		return errors.New("invalid alarm operation")
	}
	if !s.valid() {
		return errors.New("invalid alarm settings or too many alarms")
	}
	if err := c.save(s); err != nil {
		return err
	}
	c.settings = s
	return nil
}

// Tick once a second. Never replay old missed alarms after power loss or a time jump.
func (c *alarmClock) due(now time.Time) string {
	local := c.settings.local(now)
	due := ""
	if !c.timer.IsZero() && !now.Before(c.timer) {
		c.timer = time.Time{}
		due = "timer"
	}
	if !clockReady(local) || len(c.settings.Entries) == 0 {
		return due
	}
	today := local.Format(time.DateOnly)
	changed := false
	entries := c.settings.Entries[:0]
	for _, a := range c.settings.Entries {
		if a.Repeat == "once" && a.Date == "" {
			a.Date = a.next(local).Format(time.DateOnly)
			changed = true
		}
		if a.Repeat == "once" && (a.Date < today || a.Date == today && a.At < local.Format("15:04")) {
			changed = true
			continue
		}
		if a.At == local.Format("15:04") && a.next(local.Truncate(time.Minute)).Equal(local.Truncate(time.Minute)) {
			due = "alarm"
			changed = true
			if a.Repeat == "once" {
				continue
			}
			a.Last = today
		}
		entries = append(entries, a)
	}
	c.settings.Entries = entries
	if changed {
		if err := c.save(c.settings); err != nil {
			log.Printf("alarm state: %v", err)
		}
	}
	return due
}
func (c *alarmClock) start() {
	var saved alarmSettings
	if data, err := os.ReadFile(filepath.Join(configDir, alarmFile)); err == nil && json.Unmarshal(data, &saved) == nil && saved.valid() {
		c.settings = saved
	}
	go func() {
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for now := range ticker.C {
			c.Lock()
			if due := c.due(now); due != "" && c.cancel == nil {
				ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
				c.cancel = cancel
				c.ringing = due
				c.generation++
				generation := c.generation
				go func(volume int) {
					ringAlarm(ctx, volume)
					c.Lock()
					defer c.Unlock()
					// A stopped alarm may already have been replaced by another alarm.
					if generation == c.generation {
						c.cancel = nil
						c.ringing = ""
					}
					cancel()
				}(c.settings.Volume)
			}
			c.Unlock()
		}
	}()
}

// A short, ramped two-note chime on the prompt mixer. Never change media mute,
// the hardware mixer or the phone's synchronized playback level.
func alarmPCM(volume int) []byte {
	const rate = 16000
	pcm := make([]byte, rate*2*2)
	for i := 0; i < rate; i++ {
		t := float64(i) / rate
		phase := math.Mod(t, .5)
		if phase >= .34 {
			continue
		}
		hz := 660.
		if t >= .5 {
			hz = 880
		}
		envelope := min(1., phase/.015, (.34-phase)/.06)
		sample := int16(7200 * float64(volume) / 100 * envelope * math.Sin(2*math.Pi*hz*t))
		binary.LittleEndian.PutUint16(pcm[2*i:], uint16(sample))
	}
	return pcm
}
func ringAlarm(ctx context.Context, volume int) {
	device := "cmcc_prompt"
	if model == "CMCC-SL1" {
		device = "spk"
	}
	sound := alarmPCM(volume)
	for ctx.Err() == nil {
		cmd := exec.CommandContext(ctx, "aplay", "-q", "-D", device, "-t", "raw", "-f", "S16_LE", "-c", "1", "-r", "16000")
		cmd.Stdin = bytes.NewReader(sound)
		if err := cmd.Run(); err != nil && ctx.Err() == nil {
			log.Printf("alarm playback: %v", err)
			select {
			case <-ctx.Done():
				return
			case <-time.After(2 * time.Second):
			}
		}
	}
}
func serveAlarms(w http.ResponseWriter, r *http.Request) {
	var cmd alarmCommand
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&cmd) != nil {
		fail(w, 400, "invalid alarm request")
		return
	}
	if err := speakerClock.change(cmd, time.Now()); err != nil {
		fail(w, 400, err.Error())
		return
	}
	reply(w, 200, speakerClock.view(time.Now()))
}
