// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"os"
	"path/filepath"
	"testing"
)

func TestPackCommand(t *testing.T) {
	root := t.TempDir()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(root, "ui"), 0755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"index.html", "app.js.gz", "speaker.svg", "style.css.gz", "LICENSE.vue"} {
		if err := os.WriteFile(filepath.Join(root, "ui", name), []byte(name), 0644); err != nil {
			t.Fatal(err)
		}
	}
	seed := filepath.Join(root, "seed")
	pub := filepath.Join(root, "public")
	bundle := filepath.Join(root, "service.pkg")
	rust := filepath.Join(root, "cmcc-sserverd")
	elf := make([]byte, 64)
	copy(elf, "\x7fELF\x02\x01\x01")
	elf[16], elf[18] = 2, 183
	if err := os.WriteFile(rust, elf, 0755); err != nil {
		t.Fatal(err)
	}
	for path, data := range map[string][]byte{seed: key.Seed(), pub: key.Public().(ed25519.PublicKey)} {
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	args := []string{"pack", "--seed", seed, "--gateway", rust, "--rust", rust, "--ui", filepath.Join(root, "ui"), "--version", "1.2.3", "--sequence", "42", "--bundle", bundle}
	if err := run(args); err != nil {
		t.Fatal(err)
	}
	if err := run(args); err == nil {
		t.Fatal("overwrote existing output")
	}
	check := []string{"verify", "--gateway", rust, "--bundle", bundle, "--public", pub}
	if err := run(check); err == nil {
		t.Fatal("missing sequence floor")
	}
	if err := run(append(check, "--after", "41")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(bundle); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(seed, 0644); err != nil {
		t.Fatal(err)
	}
	if err := run(args); err == nil {
		t.Fatal("accepted world-readable signing key")
	}
	if err := os.Chmod(seed, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(rust, make([]byte, 128), 0755); err != nil {
		t.Fatal(err)
	}
	if err := run(args); err == nil {
		t.Fatal("accepted invalid ARM64 header")
	}
}
