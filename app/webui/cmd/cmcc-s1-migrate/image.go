// SPDX-License-Identifier: GPL-2.0-only
// This command is only installed in the S1 migration rootfs.
package main

import (
	"bytes"
	"crypto/sha1" // Android boot v0 image ID, not a trust decision
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"cmcc-speaker/webui/internal/fwupgrade"
)

const (
	page       = 2048
	eraseBlock = 128 << 10
	capacity   = 16 << 20
)

func hash(data []byte) string { return fmt.Sprintf("%x", sha256.Sum256(data)) }
func erased(data []byte) bool {
	for _, b := range data {
		if b != 0xff {
			return false
		}
	}
	return true
}

// Validate Android v0 structure, all component lengths, command line and image
// ID. The physical partition may contain extra erase padding after the image.
func validRecovery(data []byte, label string) bool {
	if len(data) <= page || len(data) > capacity || len(data)%page != 0 || string(data[:8]) != "ANDROID!" ||
		binary.LittleEndian.Uint32(data[36:]) != page || string(bytes.TrimRight(data[48:64], "\x00")) != label {
		return false
	}
	args := " " + string(bytes.TrimRight(data[64:576], "\x00")) + " "
	if !strings.Contains(args, " cmcc_s1_recovery=1 ") || strings.Contains(args, "cmcc_s1_recovery_test") || !strings.Contains(args, " rdinit=/init ") {
		return false
	}
	h := sha1.New()
	pos := page
	for _, idx := range []int{8, 16, 24} {
		n := int(binary.LittleEndian.Uint32(data[idx:]))
		if n <= 0 || n > len(data)-pos {
			return false
		}
		h.Write(data[pos : pos+n])
		h.Write(data[idx : idx+4])
		pos += (n + page - 1) / page * page
	}
	// A legacy USB install can leave non-image bytes past the Android ID's
	// coverage. Save those too, but require erased padding on v3 readback.
	return bytes.Equal(data[576:596], h.Sum(nil)) && pos <= len(data) &&
		(strings.HasPrefix(label, "S1R-") || erased(data[pos:]))
}

// A single atomically renamed file contains the whole 16 MiB logical dump.
// Its name is the digest. Never replace a backup after a partially failed write.
func backup(dir string, before []byte, legacy string, install bool) ([]byte, error) {
	if info, err := os.Lstat(dir); err == nil {
		if !info.IsDir() || info.Mode().Perm()&0077 != 0 {
			return nil, errors.New("unsafe Recovery backup directory")
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	} else if install {
		if err := os.Mkdir(dir, 0700); err != nil {
			return nil, err
		}
		if err := fwupgrade.SyncDirectory(filepath.Dir(dir)); err != nil {
			return nil, err
		}
	}
	matches, err := filepath.Glob(filepath.Join(dir, "legacy-*.bin"))
	if err != nil || len(matches) > 1 {
		return nil, errors.New("ambiguous Recovery backup")
	}
	if len(matches) == 0 {
		if !validRecovery(before, legacy) {
			return nil, errors.New("no verified legacy Recovery or backup; refusing to erase")
		}
		if !install {
			return before, nil
		}
		var stat syscall.Statfs_t
		if syscall.Statfs(dir, &stat) != nil || uint64(stat.Bavail)*uint64(stat.Bsize) < capacity+(4<<20) {
			return nil, errors.New("at least 20 MiB of free data space needed for Recovery backup")
		}
		path := filepath.Join(dir, "legacy-"+hash(before)+".bin")
		f, err := os.CreateTemp(dir, ".backup-")
		if err != nil {
			return nil, err
		}
		defer os.Remove(f.Name())
		_, err = f.Write(before)
		if err == nil {
			err = f.Sync()
		}
		cerr := f.Close()
		if err != nil {
			return nil, err
		}
		if cerr != nil {
			return nil, cerr
		}
		if err = os.Rename(f.Name(), path); err != nil {
			return nil, err
		}
		if err = fwupgrade.SyncDirectory(dir); err != nil {
			return nil, err
		}
		matches = []string{path}
	}
	path := matches[0]
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() != capacity {
		return nil, errors.New("invalid Recovery backup file")
	}
	original, err := os.ReadFile(path)
	if err != nil || !validRecovery(original, legacy) || filepath.Base(path) != "legacy-"+hash(original)+".bin" {
		return nil, errors.New("legacy Recovery backup verification failed")
	}
	return original, nil
}

// Only tolerate erased blocks, an interrupted sequential erase of the old
// partition, or sequential pages of this exact payload followed by 0xff.
func resumable(current, old, target []byte) bool {
	if len(current) != capacity || len(old) != capacity || len(target) != capacity {
		return false
	}
	off := 0
	for off < capacity && erased(current[off:off+eraseBlock]) {
		off += eraseBlock
	}
	if off == capacity || bytes.Equal(current[off:], old[off:]) {
		return true
	}
	off = 0
	for off < capacity && bytes.Equal(current[off:off+page], target[off:off+page]) {
		off += page
	}
	return off > 0 && erased(current[off:])
}

// Nothing passed to this function can name an arbitrary flash target.
type storage interface {
	readRecovery() ([]byte, error)
	programRecovery([]byte) error
	checkBootAndMisc() error
}

func migrate(dev storage, dir, legacy string, image []byte, digest string, writable, install bool) (string, error) {
	if !validRecovery(image, fwupgrade.RecoveryLabel) || len(image) >= capacity {
		return "", errors.New("invalid embedded Recovery")
	}
	target := make([]byte, capacity)
	copy(target, image)
	for i := len(image); i < capacity; i++ {
		target[i] = 0xff
	}
	if hash(target) != digest {
		return "", errors.New("embedded Recovery SHA-256 mismatch")
	}
	current, err := dev.readRecovery()
	if err != nil {
		return "", err
	}
	if len(current) != capacity {
		return "", errors.New("short Recovery read")
	}
	if bytes.Equal(current, target) {
		if !writable {
			return "ready", nil
		}
		return "reboot", nil
	}
	if validRecovery(current, fwupgrade.RecoveryLabel) {
		if writable {
			return "", errors.New("unexpected writable v3 Recovery")
		}
		return "ready", nil
	}
	if !writable {
		return "", errors.New("Recovery write window unavailable")
	}
	if err = dev.checkBootAndMisc(); err != nil {
		return "", err
	}
	old, err := backup(dir, current, legacy, install)
	if err != nil {
		return "", err
	}
	if !bytes.Equal(current, old) {
		pending, err := os.ReadFile(filepath.Join(dir, "pending"))
		if err != nil || string(pending) != digest+"\n" || !resumable(current, old, target) {
			return "", errors.New("unexpected Recovery contents; preserving backup")
		}
	}
	if !install {
		return "pending", nil
	}
	if err = fwupgrade.WriteState(filepath.Join(dir, "pending"), digest+"\n"); err != nil {
		return "", err
	}
	// Confirm the exact region we backed up is still the one being replaced.
	prior := hash(current)
	current = nil
	old = nil
	again, err := dev.readRecovery()
	if err != nil || hash(again) != prior {
		return "", errors.New("Recovery changed during backup")
	}
	if err = dev.programRecovery(image); err != nil {
		return "", err
	}
	got, err := dev.readRecovery()
	if err != nil || len(got) != capacity || hash(got) != digest || !bytes.Equal(got, target) {
		return "", errors.New("full Recovery readback failed; do not start a firmware upgrade")
	}
	if err = dev.checkBootAndMisc(); err != nil {
		return "", err
	}
	if err = os.Remove(filepath.Join(dir, "pending")); err != nil {
		return "", err
	}
	return "reboot", fwupgrade.SyncDirectory(dir)
}
