// SPDX-License-Identifier: GPL-2.0-only
package service

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"syscall"
)

// Commit is a separate operation performed by a trusted health supervisor.
// A bundle awaiting confirmation, including a partial copy left by an
// interrupted commit, is never a boot target. Boot verifies current.pkg anew.
func Commit(store string, input io.Reader, id string, pub ed25519.PublicKey, gateway string, floor uint64) (Manifest, error) {
	var empty Manifest
	dir, err := os.Open(store)
	if err != nil {
		return empty, err
	}
	defer dir.Close()
	info, err := os.Lstat(store)
	if err != nil || !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return empty, errors.New("expected private service store")
	}
	if err = syscall.Flock(int(dir.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return empty, err
	}
	current := filepath.Join(store, "current.pkg")
	if old, err := os.Open(current); err == nil {
		defer old.Close()
		prior, err := Verify(old, pub, gateway, 0, "")
		if err != nil {
			return empty, errors.New("invalid current bundle, recovery required")
		}
		floor = max(floor, prior.Sequence)
	} else if !os.IsNotExist(err) {
		return empty, err
	}
	pending := filepath.Join(store, ".pending")
	if err = os.Remove(pending); err != nil && !os.IsNotExist(err) {
		return empty, err
	}
	f, err := os.OpenFile(pending, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return empty, err
	}
	defer os.Remove(pending)
	hash := sha256.New()
	m, err := Verify(io.TeeReader(input, io.MultiWriter(f, hash)), pub, gateway, floor, "")
	if err == nil && hex.EncodeToString(hash.Sum(nil)) != id {
		err = errors.New("health approval does not match bundle")
	}
	if err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return empty, err
	}
	if err = os.Rename(pending, current); err != nil {
		return empty, err
	}
	// An error here is indeterminate. Inspect current.pkg before any retry.
	if err = dir.Sync(); err != nil {
		return empty, err
	}
	return m, nil
}
