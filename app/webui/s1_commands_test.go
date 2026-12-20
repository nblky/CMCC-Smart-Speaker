// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestS1VoiceBluetooth(t *testing.T) {
	previousModel, previousDir := model, configDir
	previousAudio, _ := cmccSnapshot()
	previousSounds := cmccSoundPreferences()
	defer func() {
		model, configDir = previousModel, previousDir
		cmccAudio.cmccAudioState = previousAudio
		cmccSounds.settings = previousSounds
	}()
	model, configDir = "CMCC-S1", t.TempDir()
	cmccAudio.MicMuted = false
	cmccSounds.settings.Operation = false
	t.Setenv("PATH", configDir)
	log := filepath.Join(configDir, "radio.log")
	t.Setenv("TEST_RADIO_LOG", log)
	for _, tool := range []string{"hciconfig", "bluetoothctl"} {
		if err := os.WriteFile(filepath.Join(configDir, tool), []byte(`#!/bin/sh
echo "${0##*/} $*" >>"$TEST_RADIO_LOG"
case "$*" in
    hci0) echo DOWN ;;
    "hci0 up"|"hci0 down"|"system-alias S1-test") ;;
    *) exit 1 ;;
esac
`), 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(configDir, "bluetooth.name"), []byte("S1-test"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, action := range []byte("BBC") {
		frame := []byte{'V', '1', action, 1, 0, 0, 0, 0, 0, 0, 0}
		code, _ := s1VoicePacket(frame, 1, 0)
		if code != action || runVoiceAction(code) != "ok" {
			t.Fatal("failed Bluetooth command", action)
		}
	}
	cmccAudio.MicMuted = true
	if runVoiceAction('B') != "blocked" {
		t.Fatal("accepted while muted")
	}
	cmccAudio.MicMuted = false
	if err := os.WriteFile(filepath.Join(configDir, localCommandFile), []byte("0"), 0600); err != nil || runVoiceAction('C') != "blocked" {
		t.Fatal("accepted while disabled", err)
	}
	want := strings.Repeat("hciconfig hci0\nhciconfig hci0 up\nbluetoothctl system-alias S1-test\n", 2) + "hciconfig hci0\nhciconfig hci0 down\n"
	if got, err := os.ReadFile(log); err != nil || string(got) != want {
		t.Fatalf("radio calls %q, %v", got, err)
	}
}

func TestS1VoiceRejections(t *testing.T) {
	for code, reason := range map[byte]string{'q': "quiet", 'e': "boundary", 'm': "multiple", 'l': "limit", 'r': "reset", 'T': "timeout", 'N': "unmatched", 'B': "", 'C': "", 0: ""} {
		if got := s1VoiceFailure(code); got != reason {
			t.Fatal(code, got)
		}
		if strings.ContainsRune("qemlrT", rune(code)) {
			if action, _ := s1VoicePacket([]byte{'V', '1', code, 1, 0, 0, 0, 0, 0, 0, 0}, 1, 0); action != 0 {
				t.Fatal("diagnostic accepted as command", code)
			}
		}
	}
}

func TestLocalVoiceIntent(t *testing.T) {
	packet := []byte{'V', '1', 'U', 0, 0, 0, 0, 0, 0, 0, 0}
	binary.LittleEndian.PutUint64(packet[3:], 3000)
	if code, at := s1VoicePacket(packet, 3150, 1000); code != 'U' || at != 3000 {
		t.Fatal(code, at)
	}
	for _, c := range [][2]uint64{{2999, 0}, {3751, 0}, {3100, 3000}, {3100, 2500}} {
		if code, at := s1VoicePacket(packet, c[0], c[1]); code != 0 || at != c[1] {
			t.Fatal(code, at)
		}
	}
	for _, data := range [][]byte{nil, packet[:10], append(packet, 0), append([]byte{'V', '1', 'X'}, packet[3:]...), append([]byte{'L'}, packet[1:]...)} {
		if code, _ := s1VoicePacket(data, 3100, 0); code != 0 {
			t.Fatal(data)
		}
	}
	origin := volumeOrigin{name: "local-voice"}
	state := cmccAudioState{Percent: 18}
	for _, step := range []int{1, -1} {
		result, err := s1MediaFrame(state, "voice-step", step, origin)
		if err != nil || result[3] != 9 || result[4] != 'J' || result[5] != s1Flag(step == 1) {
			t.Fatal(result, err)
		}
	}
	for _, bad := range []struct {
		action string
		n      int
		origin volumeOrigin
	}{
		{"volume-percent", 100, origin}, {"volume-step", 1, origin}, {"voice-step", 2, origin}, {"voice-step", 1, volumeOrigin{name: "esphome"}}, {"voice-step", 1, volumeOrigin{"local-voice", time.Second}},
	} {
		if _, e := s1MediaFrame(state, bad.action, bad.n, bad.origin); e == nil {
			t.Fatal(bad)
		}
	}
	state.MicMuted = true
	if _, e := s1MediaFrame(state, "voice-step", 1, origin); e == nil {
		t.Fatal("accepted while muted")
	}
}

func TestLocalPlaybackStatus(t *testing.T) {
	for _, tc := range []struct {
		action        byte
		state, reason string
	}{
		{'R', "playing", "already-playing"},
		{'M', "playing", "already-playing"},
		{'P', "paused", "already-paused"},
		{'R', "ready", "no-source"},
		{'P', "offline", "no-source"},
	} {
		states := map[string]receiver{"bluetooth": {State: tc.state}}
		if tc.state == "playing" {
			states["dlna"] = receiver{State: "paused"}
		}
		if src, cmd, reason := s1VoiceRoute(tc.action, musicStatus{}, states); src != "" || cmd != "" || reason != tc.reason {
			t.Fatal(tc, src, cmd, reason)
		}
	}
}

func TestLocalPlayback(t *testing.T) {
	paused := map[string]receiver{"airplay": {State: "ready"}, "dlna": {State: "ready"}, "bluetooth": {State: "paused"}}
	if source, cmd := voicePlayback('R', musicStatus{}, paused); source != "bluetooth" || cmd != "Play" {
		t.Fatal("resume paused Bluetooth", source, cmd)
	}
	states := map[string]receiver{"airplay": {State: "paused"}, "bluetooth": {State: "playing"}}
	for _, c := range []struct {
		cmd                   byte
		state, source, action string
	}{
		{'P', "playing", "queue", "pause"}, {'P', "paused", "bluetooth", "Pause"}, {'N', "", "bluetooth", "Next"},
		{'R', "paused", "", ""}, {'S', "playing", "queue", "stop"}, {'A', "playing", "queue", "prev"}, {'M', "playing", "", ""},
	} {
		if s, a := voicePlayback(c.cmd, musicStatus{State: c.state}, states); s != c.source || a != c.action {
			t.Fatal(c, s, a)
		}
	}
	delete(states, "bluetooth")
	if s, a := voicePlayback('M', musicStatus{}, states); s != "airplay" || a != "Play" {
		t.Fatal(s, a)
	}
	if s, a := voicePlayback('P', musicStatus{}, states); s != "" || a != "" {
		t.Fatal("pause resumed media")
	}
	if s, a := voicePlayback('R', musicStatus{State: "paused"}, states); s != "queue" || a != "resume" {
		t.Fatal(s, a)
	}
}

func TestLocalSetting(t *testing.T) {
	old := configDir
	configDir = t.TempDir()
	defer func() { configDir = old }()
	if !s1CommandsEnabled() {
		t.Fatal("expected on")
	}
	for _, v := range []int{0, 1} {
		if err := setS1Local(&v); err != nil || s1CommandsEnabled() != (v == 1) {
			t.Fatal(err)
		}
	}
	if setS1Local(nil) == nil {
		t.Fatal("missing value")
	}
}
