// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestAlarmPersistenceAndScheduling(t *testing.T) {
	old := configDir
	configDir = t.TempDir()
	t.Cleanup(func() { configDir = old })
	c := alarmClock{settings: alarmSettings{Offset: 480, Volume: 40}}
	// Friday evening UTC is Saturday morning in Shanghai.
	now := time.Date(2026, 12, 18, 22, 59, 45, 0, time.UTC)
	add := alarmCommand{Action: "add", At: "07:00", Repeat: "once"}
	if err := c.change(add, now); err != nil {
		t.Fatal(err)
	}
	if err := c.change(add, now); err == nil {
		t.Fatal("duplicate alarm accepted")
	}
	add.Repeat = "weekdays"
	if err := c.change(add, now); err != nil {
		t.Fatal(err)
	}
	var saved alarmSettings
	raw, err := os.ReadFile(filepath.Join(configDir, alarmFile))
	if err != nil || json.Unmarshal(raw, &saved) != nil || !saved.valid() || saved.Entries[0].Date != "2026-12-19" {
		t.Fatal(string(raw), err)
	}
	c.settings = saved
	if got := c.view(now)["next"]; got != "07:00" {
		t.Fatal(got)
	}
	if c.due(now) != "" || c.due(now.Add(15*time.Second)) != "alarm" || c.due(now.Add(16*time.Second)) != "" || len(c.settings.Entries) != 1 {
		t.Fatal("one-time alarm delivery")
	}
	monday := now.Add(48*time.Hour + 15*time.Second)
	if c.due(monday) != "alarm" || c.due(monday.Add(time.Second)) != "" {
		t.Fatal("weekday alarm delivery")
	}
	raw, _ = os.ReadFile(filepath.Join(configDir, alarmFile))
	if json.Unmarshal(raw, &saved) != nil || len(saved.Entries) != 1 || saved.Entries[0].Last != "2026-12-21" {
		t.Fatal(string(raw))
	}
	if err := c.change(alarmCommand{Action: "delete", At: "07:00", Repeat: "weekdays"}, monday); err != nil || len(c.settings.Entries) != 0 {
		t.Fatal(err)
	}
}
func TestAlarmWaitingClockAndTimer(t *testing.T) {
	old := configDir
	configDir = t.TempDir()
	t.Cleanup(func() { configDir = old })
	now := time.Unix(0, 0)
	c := alarmClock{settings: alarmSettings{Volume: 40}}
	for _, req := range []alarmCommand{{Action: "settings", Offset: 900, Volume: 50}, {Action: "timer", Seconds: -1}, {Action: "add", At: "25:02", Repeat: "daily"}} {
		if c.change(req, now) == nil {
			t.Fatal(req)
		}
	}
	if c.change(alarmCommand{Action: "add", At: "00:00", Repeat: "daily"}, now) != nil || c.due(now) != "" || c.view(now)["clockReady"] != false {
		t.Fatal("clock not synchronized")
	}
	if c.change(alarmCommand{Action: "timer", Seconds: 1}, now) != nil || c.view(now)["timerFirst"] != true || c.due(now.Add(time.Second)) != "timer" || c.due(now.Add(2*time.Second)) != "" {
		t.Fatal("countdown did not fire exactly once")
	}
	ctx, cancel := context.WithCancel(context.Background())
	c.cancel = cancel
	c.ringing = "alarm"
	if !c.silence() || ctx.Err() == nil || c.silence() {
		t.Fatal("stop should consume first key press only")
	}
	if pcm := alarmPCM(50); len(pcm) != 64000 || bytes.Equal(pcm, make([]byte, len(pcm))) {
		t.Fatal("invalid alarm PCM")
	}
}
func TestWiFiReportRequiresAuthenticatedSession(t *testing.T) {
	old := webAuth
	t.Cleanup(func() { webAuth = old; delete(sessions, "test-report") })
	webAuth = loginConfig{Scope: "wifi", Password: "test"}
	for _, ttl := range []time.Duration{-time.Minute, time.Minute} {
		sessions["test-report"] = time.Now().Add(ttl)
		r := httptest.NewRequest("POST", "http://192.168.1.70/api/diagnostics", nil)
		r.RemoteAddr = "192.168.1.23:1234"
		r.Header.Set("X-CMCC-Request", "1")
		r.AddCookie(&http.Cookie{Name: "cmcc", Value: "test-report"})
		r = r.WithContext(context.WithValue(r.Context(), http.LocalAddrContextKey, &net.TCPAddr{IP: net.ParseIP("192.168.1.70"), Port: 80}))
		w := httptest.NewRecorder()
		serve(w, r)
		if ttl < 0 && w.Code != 401 || ttl > 0 && (w.Code != 200 || !strings.Contains(w.Body.String(), "[dmesg]")) {
			t.Fatal(ttl, w.Code)
		}
	}
}
func TestSoundSettingsAndCeiling(t *testing.T) {
	s := userEQSettings{Enabled: true, Profile: "factory", Attenuation: 20, Initial: 25, Tone: [3]int{-3, 0, 0}}
	if !s.valid() || !strings.HasPrefix(string(renderUserCurve(s, 48000)), "48000 3 ") {
		t.Fatal("tone not applied")
	}
	s.Enabled = false
	if !strings.HasPrefix(string(renderUserCurve(s, 44100)), "44100 0 0.1") {
		t.Fatal("volume cap bypassed with EQ off")
	}
	s.Initial = 101
	if s.valid() {
		t.Fatal("invalid startup volume accepted")
	}
}
