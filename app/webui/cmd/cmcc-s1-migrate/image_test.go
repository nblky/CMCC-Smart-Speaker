// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"bytes"
	"crypto/sha1"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"cmcc-speaker/webui/internal/fwupgrade"
)

const testLegacy = "S1R-0123456789ab"

func androidImage(label string) []byte {
	b := make([]byte, 4*page)
	copy(b, "ANDROID!")
	copy(b[48:], label)
	copy(b[64:], "rdinit=/init cmcc_s1_recovery=1")
	binary.LittleEndian.PutUint32(b[36:], page)
	h := sha1.New()
	for i, n := range []int{8, 16, 24} {
		binary.LittleEndian.PutUint32(b[n:], page)
		s := b[(i+1)*page : (i+2)*page]
		copy(s, label)
		h.Write(s)
		h.Write(b[n : n+4])
	}
	copy(b[576:], h.Sum(nil))
	return b
}

func partitionImage(img []byte) []byte {
	b := bytes.Repeat([]byte{0xff}, capacity)
	copy(b, img)
	return b
}

type simulatedNAND struct {
	data                        []byte
	writes                      int
	interrupt, corrupt, badBoot bool
}

func (n *simulatedNAND) readRecovery() ([]byte, error) { return n.data, nil }
func (n *simulatedNAND) checkBootAndMisc() error {
	if n.badBoot {
		return errors.New("unexpected boot")
	}
	return nil
}
func (n *simulatedNAND) programRecovery(img []byte) error {
	n.writes++
	if n.interrupt {
		n.data = partitionImage(img[:page])
		return errors.New("interrupted")
	}
	n.data = partitionImage(img)
	if n.corrupt {
		n.data[capacity-1] = 0
	}
	return nil
}

func TestMigrationRecovery(t *testing.T) {
	legacy := partitionImage(androidImage(testLegacy))
	legacy[5*page] = 123 // observed trailing data must survive backup
	image := androidImage(fwupgrade.RecoveryLabel)
	expected := partitionImage(image)
	digest := hash(expected)
	dir := filepath.Join(t.TempDir(), "backup")
	n := &simulatedNAND{data: legacy}
	try := func(writable, install bool, want string, count int) {
		t.Helper()
		state, err := migrate(n, dir, testLegacy, image, digest, writable, install)
		if state != want || (err == nil) != (want != "") || n.writes != count {
			t.Fatalf("got %s (%v), %d writes, want %q %d", state, err, n.writes, want, count)
		}
	}
	try(false, true, "", 0)
	try(true, false, "pending", 0)
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("check created state")
	}
	n.badBoot = true
	try(true, true, "", 0)
	n.badBoot = false
	n.data = partitionImage(nil)
	try(true, true, "", 0)
	n.data = legacy
	n.interrupt = true
	try(true, true, "", 1)
	n.interrupt = false
	file := filepath.Join(dir, "legacy-"+hash(legacy)+".bin")
	saved, err := os.ReadFile(file)
	if err != nil || !bytes.Equal(saved, legacy) {
		t.Fatal("missing initial partition backup", err)
	}
	n.data[capacity-1] = 0
	try(true, true, "", 1)
	n.data[capacity-1] = 0xff
	try(true, false, "pending", 1)
	try(true, true, "reboot", 2)
	try(true, true, "reboot", 2)
	try(false, true, "ready", 2)
	if !bytes.Equal(n.data, expected) {
		t.Fatal("wrong final flash contents")
	}
	saved, err = os.ReadFile(file)
	if err != nil || !bytes.Equal(saved, legacy) {
		t.Fatal("backup overwritten")
	}
}

func TestMigrationRejectsCorruption(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "backup")
	image := androidImage(fwupgrade.RecoveryLabel)
	digest := hash(partitionImage(image))
	n := &simulatedNAND{data: partitionImage(androidImage(testLegacy)), corrupt: true}
	for i, tc := range []struct {
		label, sha string
		writes     int
	}{{"S1R-other", digest, 0}, {testLegacy, "bad hash", 0}, {testLegacy, digest, 1}} {
		if _, err := migrate(n, dir, tc.label, image, tc.sha, true, true); err == nil || n.writes != tc.writes {
			t.Fatalf("case %d: writes %d err %v", i, n.writes, err)
		}
	}
	paths, _ := filepath.Glob(filepath.Join(dir, "legacy-*.bin"))
	if len(paths) != 1 {
		t.Fatal(paths)
	}
	if err := os.WriteFile(paths[0], []byte("bad"), 0600); err != nil {
		t.Fatal(err)
	}
	n.data = partitionImage(nil)
	if _, err := migrate(n, dir, testLegacy, image, digest, true, true); err == nil || n.writes != 1 {
		t.Fatal("corrupted backup allowed erase")
	}
}
