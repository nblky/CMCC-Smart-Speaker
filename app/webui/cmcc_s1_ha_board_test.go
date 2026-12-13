// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"errors"
	"testing"
	"time"
)

func TestWiFiSignalSampler(t *testing.T) {
	var signal wifiSignalSampler
	for _, test := range []struct {
		data string
		err  error
		want int // Zero means the snapshot must omit wifi_signal.
		next time.Duration
	}{
		{"LINKSPEED=144\nRSSI=-65\nNOISE=-91", nil, -65, time.Minute},
		{"RSSI=-66", nil, -66, 5 * time.Second},
		{"RSSI=-127", nil, -127, 5 * time.Second},
		{"RSSI=-65", nil, -65, time.Minute},
		{"RSSI=-70", errors.New("timeout"), 0, time.Minute},
		{"RSSI=-1", nil, -1, time.Minute},
		{"RSSI=-128", nil, 0, time.Minute},
		{"RSSI=0", nil, 0, time.Minute},
		{"RSSI=42", nil, 0, time.Minute},
		{"RSSI=invalid", nil, 0, time.Minute},
		{"LINKSPEED=0", nil, 0, time.Minute},
		{"RSSI=-72", nil, -72, 5 * time.Second},
		{"RSSI=-51", nil, -51, time.Minute},
	} {
		calls := 0
		next := signal.poll(func(cmd string) (string, error) {
			calls++
			if cmd != "SIGNAL_POLL" {
				t.Fatalf("unexpected command: %q", cmd)
			}
			return test.data, test.err
		})
		if next != test.next {
			t.Errorf("%q: next poll in %v, want %v", test.data, next, test.next)
		}
		// The board creates a fresh snapshot every two seconds between polls.
		for elapsed := time.Duration(0); elapsed < test.next; elapsed += 2 * time.Second {
			state := make(map[string]any)
			signal.addTo(state)
			got, ok := state["wifi_signal"]
			if ok != (test.want != 0) || (ok && got != test.want) {
				t.Fatalf("%q at %v: wifi_signal=%v, want %d", test.data, elapsed, got, test.want)
			}
		}
		if calls != 1 {
			t.Fatalf("%q: got %d queries, want one", test.data, calls)
		}
	}
}
