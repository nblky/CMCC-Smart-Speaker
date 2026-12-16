// SPDX-License-Identifier: GPL-2.0-only
// Host-only converter for devices still running a signed-release verifier.
package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"cmcc-speaker/webui/internal/fwupgrade"
)

type legacyTarget struct {
	open          func(io.Reader) (*fwupgrade.Package, error)
	model, format string
	limit         int64
}

var targets = map[string]legacyTarget{
	"cmcc-s1":       {fwupgrade.Open, "CMCC-S1", "cmcc-s1-sysupgrade-v2", fwupgrade.UploadLimit},
	"cmcc-sl1":      {fwupgrade.OpenSL1, "CMCC-SL1", "cmcc-sl1-ab-v1", fwupgrade.SL1BootLimit + fwupgrade.SL1SystemLimit + 1<<20},
	"cmcc-mini-s1i": {fwupgrade.OpenMiniS1, "MINI-S1", "cmcc-mini-s1-recovery-v1", fwupgrade.MiniS1RAMUploadLimit},
}

func main() {
	if len(os.Args) != 6 {
		fmt.Fprintln(os.Stderr, "usage: cmcc-transition BOARD VERSION LEGACY-KEY-DIR RELEASE OUTPUT")
		os.Exit(2)
	}
	if err := convert(os.Args[1], os.Args[2], os.Args[3], os.Args[4], os.Args[5]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func convert(board, version, dir, input, dest string) error {
	target, ok := targets[board]
	if !ok {
		return errors.New("unknown transition target")
	}
	if filepath.Clean(input) == filepath.Clean(dest) {
		return errors.New("transition output must not replace the release")
	}
	pub, err := os.ReadFile(filepath.Join(dir, "public"))
	if err != nil || len(pub) != ed25519.PublicKeySize {
		return errors.New("original legacy public key required; do not generate a replacement")
	}
	key, err := os.ReadFile(filepath.Join(dir, "private"))
	if err != nil || len(key) != ed25519.PrivateKeySize || !bytes.Equal(key, ed25519.NewKeyFromSeed(key[:ed25519.SeedSize])) || !bytes.Equal(key[ed25519.SeedSize:], pub) {
		return errors.New("original matching legacy private key required")
	}
	f, err := os.Open(input)
	if err != nil {
		return err
	}
	defer f.Close()
	p, err := target.open(f)
	if err != nil {
		return err
	}
	if p.Manifest.Version != version {
		return errors.New("release version does not match requested transition version")
	}
	tmp, err := os.CreateTemp(filepath.Dir(dest), ".transition-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	if err := wrap(tmp, p, target, key); err != nil {
		return err
	}
	info, err := tmp.Stat()
	if err != nil || info.Size() > target.limit {
		return errors.New("transition exceeds legacy upload capacity")
	}
	if err := tmp.Chmod(0644); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), dest)
}

func wrap(out io.Writer, p *fwupgrade.Package, target legacyTarget, key ed25519.PrivateKey) error {
	m := p.Manifest
	system, boot := m.ImageNames()
	m.Model, m.Format = target.model, target.format
	raw, err := json.Marshal(m)
	if err != nil {
		return err
	}
	gz, err := gzip.NewWriterLevel(out, gzip.BestSpeed)
	if err != nil {
		return err
	}
	tw := tar.NewWriter(gz)
	entry := func(name string) fwupgrade.ApplyImage {
		return func(img fwupgrade.Image, r io.Reader) error {
			if err := tw.WriteHeader(&tar.Header{Name: name, Size: img.Bytes, Mode: 0644, Format: tar.FormatUSTAR}); err != nil {
				return err
			}
			_, err := io.CopyN(tw, r, img.Bytes)
			return err
		}
	}
	for i, data := range [][]byte{raw, ed25519.Sign(key, raw)} {
		name := []string{"manifest.json", "manifest.sig"}[i]
		if err := entry(name)(fwupgrade.Image{Bytes: int64(len(data))}, bytes.NewReader(data)); err != nil {
			return err
		}
	}
	// Publish nothing until the normal verifier has consumed both images and
	// checked the trailer. Old and new packages carry byte-identical payloads.
	if err := p.Walk(entry(system), entry(boot)); err != nil {
		return err
	}
	if err := tw.Close(); err != nil {
		return err
	}
	return gz.Close()
}
