// SPDX-License-Identifier: GPL-2.0-only
package service

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"cmcc-speaker/webui/internal/fwupgrade"
)

// Use three fixed files. An interrupted upload can never overwrite either
// committed release. Only the directory-synced state.json selects boot files.
type release struct {
	Slot     string `json:"slot"`
	SHA256   string `json:"sha256"`
	Sequence uint64 `json:"sequence"`
}
type selection struct {
	High    uint64  `json:"highestSequence"`
	Current release `json:"current"`
	Prior   release `json:"previous"`
}

func validID(id string) bool {
	raw, err := hex.DecodeString(id)
	return err == nil && len(raw) == sha256.Size && hex.EncodeToString(raw) == id
}
func (r release) valid() bool {
	return (r.Slot == "a" || r.Slot == "b" || r.Slot == "c") && validID(r.SHA256) && r.Sequence > 0
}
func (s selection) valid() bool {
	if s.Current != (release{}) && (!s.Current.valid() || s.Current.Sequence > s.High) {
		return false
	}
	return s.Prior == (release{}) || (s.Prior.valid() && s.Prior.Slot != s.Current.Slot && s.Prior.Sequence < s.Current.Sequence)
}

// Slots is used only under the caller's exclusive upgrade lock. Switch starts
// and probes a verified slot in RAM. An empty slot selects the embedded copy.
type Slots struct {
	Store, RAM string
	Key        ed25519.PublicKey
	Gateway    string
	Switch     func(slot string) error
}

func (d Slots) read() (selection, error) {
	var state selection
	raw, err := ReadRegular(filepath.Join(d.Store, "state.json"), 1024)
	if os.IsNotExist(err) {
		// Missing metadata on a populated store must not reset the floor.
		for _, name := range []string{"a.pkg", "b.pkg", "c.pkg"} {
			if _, err := os.Lstat(filepath.Join(d.Store, name)); !os.IsNotExist(err) {
				return state, errors.New("service metadata missing, recovery required")
			}
		}
		return state, nil
	}
	if err != nil {
		return state, err
	}
	if json.Unmarshal(raw, &state) != nil || !state.valid() {
		return selection{}, errors.New("invalid service metadata")
	}
	canonical, _ := json.Marshal(state)
	if !bytes.Equal(canonical, raw) {
		return selection{}, errors.New("noncanonical service metadata")
	}
	return state, nil
}
func (d Slots) write(state selection) error {
	raw, err := json.Marshal(state)
	if err != nil || !state.valid() {
		return errors.New("invalid service selection")
	}
	return fwupgrade.WriteState(filepath.Join(d.Store, "state.json"), string(raw))
}
func (d Slots) stage(slot string, src io.Reader, id string, floor uint64) (release, error) {
	var r release
	target := filepath.Join(d.RAM, slot)
	if err := os.RemoveAll(target); err != nil {
		return r, err
	}
	h := sha256.New()
	m, err := Verify(io.TeeReader(src, h), d.Key, d.Gateway, floor, target)
	if err != nil {
		return r, err
	}
	if hex.EncodeToString(h.Sum(nil)) != id {
		os.RemoveAll(target)
		return r, errors.New("service package digest mismatch")
	}
	return release{slot, id, m.Sequence}, nil
}
func (d Slots) load(r release) error {
	path := filepath.Join(d.Store, r.Slot+".pkg")
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		return errors.New("invalid service package file")
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	saved, err := d.stage(r.Slot, f, r.SHA256, 0)
	if err != nil {
		return err
	}
	if saved != r {
		return errors.New("service sequence mismatch")
	}
	return d.Switch(r.Slot)
}

// Restore runs once after a healthy embedded startup. Try at most two signed
// packages, never unconfirmed files. A rollback retains the anti-downgrade floor.
func (d Slots) Restore() (string, error) {
	s, err := d.read()
	if err != nil || s.Current.Slot == "" {
		return "", err
	}
	failed := d.load(s.Current)
	if failed == nil {
		return s.Current.Slot, nil
	}
	// Return to the known baseline before reusing any failed slot.
	if err := d.Switch(""); err != nil {
		return "", errors.Join(failed, err)
	}
	os.RemoveAll(filepath.Join(d.RAM, s.Current.Slot))
	next := selection{High: s.High}
	if s.Prior.Slot != "" {
		if err := d.load(s.Prior); err == nil {
			next.Current = s.Prior
		} else {
			failed = errors.Join(failed, err)
			if err := d.Switch(""); err != nil {
				return "", errors.Join(failed, err)
			}
			os.RemoveAll(filepath.Join(d.RAM, s.Prior.Slot))
		}
	}
	return next.Current.Slot, errors.Join(fmt.Errorf("service recovery: %w", failed), d.write(next))
}

// Install verifies a stream while staging on noexec data and a private tmpfs.
// The trusted launcher must have checked the actual active slot under the lock.
func (d Slots) Install(input io.Reader, id, active string) (uint64, error) {
	if !validID(id) {
		return 0, errors.New("invalid approved digest")
	}
	s, err := d.read()
	if err != nil {
		return 0, err
	}
	if active != s.Current.Slot {
		return 0, errors.New("running service differs from selection")
	}
	if s.High == 0 {
		// Publish the initial floor before even a partial file can exist.
		if err = d.write(s); err != nil {
			return 0, err
		}
	}
	slot := ""
	for _, name := range []string{"a", "b", "c"} {
		if name != s.Current.Slot && name != s.Prior.Slot {
			slot = name
			break
		}
	}
	path := filepath.Join(d.Store, slot+".pkg")
	if err = os.Remove(path); err != nil && !os.IsNotExist(err) {
		return 0, err
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return 0, err
	}
	candidate, err := d.stage(slot, io.TeeReader(input, file), id, s.High)
	if err == nil {
		err = file.Sync()
	}
	err = errors.Join(err, file.Close())
	if err == nil {
		err = fwupgrade.SyncDirectory(d.Store)
	}
	if err != nil {
		os.Remove(path)
		os.RemoveAll(filepath.Join(d.RAM, slot))
		return 0, err
	}
	if err = d.Switch(slot); err == nil {
		next := selection{High: candidate.Sequence, Current: candidate, Prior: s.Current}
		err = d.write(next)
		if err != nil {
			// A post-rename directory fsync error is indeterminate. Never
			// delete a possibly committed package or overwrite its floor.
			actual, readErr := d.read()
			if readErr != nil || actual != s {
				return 0, errors.Join(err, readErr)
			}
		}
	}
	if err != nil {
		restore := d.Switch(active)
		if restore != nil {
			restore = errors.Join(restore, d.Switch(""))
		}
		if restore == nil {
			os.RemoveAll(filepath.Join(d.RAM, slot))
		}
		os.Remove(path)
		return 0, errors.Join(err, restore)
	}
	if active != "" {
		os.RemoveAll(filepath.Join(d.RAM, active))
	}
	if s.Prior.Slot != "" {
		os.Remove(filepath.Join(d.Store, s.Prior.Slot+".pkg"))
	}
	return candidate.Sequence, nil
}
