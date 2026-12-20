// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"strings"
	"testing"
	"time"
)

func TestS1AudioHistoryPrivacyAndOrder(t *testing.T) {
	old := model
	t.Cleanup(func() { model = old })
	model = "CMCC-S1"
	var history s1AudioTrace
	for range len(history.events) {
		history.record(volumeOrigin{name: "web"}, 10, 20)
	}
	history.record(volumeOrigin{name: "voice=speaking"}, 0, 0)
	history.record(socketVolumeOrigin("/run/cmcc-volume-1234/reply"), 100, 40)
	history.record(volumeOrigin{name: "key-115", held: 90 * time.Millisecond}, 40, 42)
	history.record(socketVolumeOrigin("/tmp/secret-client"), 42, 100)
	history.record(volumeOrigin{name: "key-115", held: 65 * time.Millisecond}, 100, 100)
	var b strings.Builder
	history.report(&b)
	lines := strings.Split(strings.TrimSpace(b.String()), "\n")
	if len(lines) != len(history.events) || strings.Contains(b.String(), "secret") {
		t.Fatal(b.String())
	}
	want := []string{"voice=speaking", "tr-volume level=100->40", "key-115 held_ms=90 level=40->42", "socket level=42->100", "key-115 held_ms=65 level=100->100"}
	for i, line := range lines[len(lines)-len(want):] {
		if !strings.HasSuffix(line, "Z "+want[i]) {
			t.Errorf("got %q, want suffix %q", line, want[i])
		}
	}
}

func TestS1VolumeStepsRequireSeparateContacts(t *testing.T) {
	for _, cmd := range []string{"volume-step 1", "volume-step -1", "CMCC_VOLUME_STATE:40,40"} {
		if err := cmccVolumeCommand(cmd, "/run/cmcc-volume-1234/reply"); err == nil {
			t.Fatalf("accepted %q as a receiver volume command", cmd)
		}
	}
	var contact cmccKeyContact
	contact.observe(cmccKeyEvent{0, cmccKeyVolumeUp, 1})
	for i := 1; i <= 8; i++ {
		contact.observe(cmccKeyEvent{time.Duration(i) * 4 * time.Second, cmccKeyVolumeUp, 2})
		if contact.key() != 0 {
			t.Fatal("EV_KEY auto-repeat alone generated a volume step")
		}
	}
	contact.observe(cmccKeyEvent{33 * time.Second, cmccKeyVolumeUp, 0})
	if contact.key() != cmccKeyVolumeUp || contact.held != 33*time.Second {
		t.Fatalf("bad released key %+v", contact)
	}
}
