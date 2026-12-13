// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"encoding/binary"
	"fmt"
	"math"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Runs only in the isolated Native API container, without starting the UI
// or accessing board hardware.
func TestHouseholdFixture(t *testing.T) {
	if os.Getenv("CMCC_TEST_HOUSEHOLD") != "1" {
		t.Skip("container fixture only")
	}
	configDir = t.TempDir()
	serveHousehold()
	t.Fatal("household service exited")
}

func TestVoiceGroupSingleWinner(t *testing.T) {
	a := &voiceAuthority{}
	results := make(chan int, 3)
	for _, score := range []int{50, 90, 70} {
		go func() {
			if a.vote(score) {
				results <- score
			} else {
				results <- 0
			}
		}()
	}
	if total := <-results + <-results + <-results; total != 90 || a.vote(100) {
		t.Fatalf("winner total %d", total)
	}
}

func groupForTest(t *testing.T, digit string) *voiceGroup {
	t.Helper()
	path := filepath.Join(t.TempDir(), "group.json")
	data := fmt.Sprintf(`{"coordinator":"192.168.1.1","key":"%s"}`, strings.Repeat(digit, 64))
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	g, err := loadVoiceGroup(path)
	if err != nil {
		t.Fatal(err)
	}
	return g
}

func TestVoiceGroupSyncAndIsolation(t *testing.T) {
	g, other := groupForTest(t, "b"), groupForTest(t, "a")
	a := &voiceAuthority{persist: func(voiceProfiles) error { return nil }}
	call := func(client *voiceGroup, q voiceRequest) voiceReply {
		s, c := net.Pipe()
		go g.serve(s, a)
		return client.request(c, q)
	}
	lease := strings.Repeat("x", 32)
	if call(other, voiceRequest{Op: "reserve", Lease: lease}).OK {
		t.Fatal("wrong family accepted")
	}
	if !call(g, voiceRequest{Op: "reserve", Lease: lease}).OK || a.vote(20) {
		t.Fatal("enrollment did not suppress wake")
	}
	v := voiceVector{1}
	if call(g, voiceRequest{Op: "save", Slot: 9, Lease: lease, Template: &v}).OK {
		t.Fatal("ninth slot")
	}
	if !call(g, voiceRequest{Op: "save", Slot: 8, Lease: lease, Template: &v}).OK {
		t.Fatal("save failed")
	}
	r := call(g, voiceRequest{Op: "pull"})
	if r.Profiles == nil || r.Profiles.identify(v) != "成员8" {
		t.Fatal("missing replicated voice")
	}
	rev := r.Profiles.Revision
	if call(g, voiceRequest{Op: "pull", Revision: rev}).Profiles != nil {
		t.Fatal("unchanged templates sent")
	}
	if call(g, voiceRequest{Op: "delete", Slot: 8, Lease: lease}).OK {
		t.Fatal("reused lease")
	}
	call(g, voiceRequest{Op: "reserve", Lease: lease})
	if !call(g, voiceRequest{Op: "delete", Slot: 8, Lease: lease}).OK {
		t.Fatal("delete failed")
	}
	if r = call(g, voiceRequest{Op: "pull", Revision: rev}); r.Profiles == nil || r.Profiles.count() != 0 {
		t.Fatal("stale template")
	}
}

func testUtterance(hz float64) []byte {
	pcm := make([]byte, 51200)
	for i := 3200; i < 22400; i++ {
		phase := 2 * math.Pi * hz * float64(i) / 16000
		sample := int16(2400*math.Sin(phase) + 900*math.Sin(3*phase))
		binary.LittleEndian.PutUint16(pcm[2*i:], uint16(sample))
	}
	return pcm
}

func TestVoiceEnrollment(t *testing.T) {
	old := configDir
	configDir = t.TempDir()
	t.Cleanup(func() { configDir = old })
	a := &voiceAuthority{persist: storeVoiceProfiles}
	var output []string
	h := household{exchange: a.handle, online: true, completed: make(chan voiceResult, 1), send: func(s string) { output = append(output, s) }}
	h.command([]byte("enroll 8"))
	h.detect("1", testUtterance(150), true)
	if h.session == nil || h.running {
		t.Fatal("missing local confirmation")
	}
	h.command([]byte("confirm"))
	h.detect("1", make([]byte, 51200), true)
	if h.running {
		t.Fatal("silence accepted")
	}
	run := func(training bool, hz float64) {
		t.Helper()
		h.detect("2", testUtterance(hz), training)
		select {
		case r := <-h.completed:
			h.result(r)
		case <-time.After(time.Second):
			t.Fatal("extractor timeout")
		}
	}
	run(true, 150)
	run(true, 290)
	if len(h.session.samples) != 1 {
		t.Fatal("different sample not rejected")
	}
	run(true, 150)
	if a.data.count() != 0 {
		t.Fatal("committed early")
	}
	run(true, 150)
	stored, err := loadVoiceProfiles()
	if h.session != nil || err != nil || stored.count() != 1 {
		t.Fatal("missing enrollment", output, err)
	}
	run(false, 150)
	if output[len(output)-1] != "speaker 2 成员8" {
		t.Fatal(output)
	}
	run(false, 290)
	if output[len(output)-2] != "yes 2" || output[len(output)-1] != "speaker 2 未知" {
		t.Fatal("guest blocked or mislabeled", output)
	}
	h.command([]byte("enroll 8"))
	h.command([]byte("confirm"))
	run(true, 290)
	h.command([]byte("cancel"))
	if h.profiles != stored {
		t.Fatal("cancel changed the previous template")
	}
	h.command([]byte("delete 8"))
	h.tick(time.Now().Add(time.Minute))
	if h.session != nil || h.profiles != stored {
		t.Fatal("timeout deleted template")
	}
	h.command([]byte("delete 8"))
	h.command([]byte("confirm"))
	if h.profiles.count() != 0 {
		t.Fatal("template not deleted")
	}
}
