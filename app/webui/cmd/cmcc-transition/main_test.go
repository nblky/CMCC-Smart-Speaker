// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"hash/crc32"
	"io"
	"os"
	"path/filepath"
	"testing"

	"cmcc-speaker/webui/internal/fwupgrade"
)

// Build a small but structurally valid v2 package. MINI also changes the wire
// model and must retain the original image names during conversion.
func miniRelease(t *testing.T, dir string) string {
	t.Helper()
	system, boot := make([]byte, 0x1f000), make([]byte, 65)
	for off, n := range map[int]uint32{0: 0x06101831, 20: 6, 32: 2048, 36: 0x1f000, 40: 1, 44: 581} {
		binary.LittleEndian.PutUint32(system[off:], n)
	}
	for off, n := range map[int]uint32{0: 0x27051956, 12: 1, 16: 0x81f00000, 20: 0x81f00000, 24: crc32.ChecksumIEEE(boot[64:]), 28: 0x05050200} {
		binary.BigEndian.PutUint32(boot[off:], n)
	}
	copy(boot[32:], "MINI-S1I test NAND")
	binary.BigEndian.PutUint32(boot[4:], crc32.ChecksumIEEE(boot[:64]))
	image := func(data []byte) fwupgrade.Image {
		sum := sha256.Sum256(data)
		return fwupgrade.Image{Bytes: int64(len(data)), SHA256: hex.EncodeToString(sum[:])}
	}
	m := fwupgrade.Manifest{Model: fwupgrade.MiniS1Model, Format: fwupgrade.MiniS1Format, Version: "test", Kernel: "test", System: image(system), Boot: image(boot)}
	raw, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	gz := gzip.NewWriter(&b)
	tw := tar.NewWriter(gz)
	for i, data := range [][]byte{raw, []byte(image(raw).SHA256), system, boot} {
		name := []string{"manifest.json", "manifest.sha256", "system.ubifs", "kernel.uImage"}[i]
		if err := tw.WriteHeader(&tar.Header{Name: name, Size: int64(len(data))}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "release.tar.gz")
	if err := os.WriteFile(path, b.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestTransitionIsOnlyForLegacyDevices(t *testing.T) {
	dir := t.TempDir()
	in, out := miniRelease(t, dir), filepath.Join(dir, "transition.tar.gz")
	convertMini := func() error { return convert("cmcc-mini-s1i", "test", dir, in, out) }
	if convertMini() == nil {
		t.Fatal("accepted missing key")
	}
	if _, err := os.Stat(filepath.Join(dir, "private")); !os.IsNotExist(err) {
		t.Fatal("generated a replacement key")
	}
	pub, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "private"), key, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "public"), make([]byte, 32), 0600); err != nil {
		t.Fatal(err)
	}
	if convertMini() == nil {
		t.Fatal("accepted unrelated keys")
	}
	if err := os.WriteFile(filepath.Join(dir, "public"), pub, 0600); err != nil {
		t.Fatal(err)
	}
	if convert("cmcc-s1", "test", dir, in, out) == nil || convert("cmcc-mini-s1i", "wrong", dir, in, out) == nil {
		t.Fatal("accepted wrong model or version")
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Fatal("published a failed conversion")
	}
	if err := convertMini(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fwupgrade.OpenMiniS1(bytes.NewReader(data)); err == nil {
		t.Fatal("new verifier accepted an old envelope")
	}
	gz, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	read := func(name string) []byte {
		t.Helper()
		h, err := tr.Next()
		if err != nil || h.Name != name {
			t.Fatalf("expected %s, got %v: %v", name, h, err)
		}
		b, err := io.ReadAll(tr)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	raw := read("manifest.json")
	var m fwupgrade.Manifest
	if !ed25519.Verify(pub, raw, read("manifest.sig")) || json.Unmarshal(raw, &m) != nil || m.Model != "MINI-S1" || m.Format != "cmcc-mini-s1-recovery-v1" {
		t.Fatal("invalid legacy manifest")
	}
	for i, image := range []fwupgrade.Image{m.System, m.Boot} {
		b := read([]string{"system.ubifs", "kernel.uImage"}[i])
		sum := sha256.Sum256(b)
		if hex.EncodeToString(sum[:]) != image.SHA256 || int64(len(b)) != image.Bytes {
			t.Fatal("changed payload")
		}
	}
	if _, err := tr.Next(); err != io.EOF {
		t.Fatal("extra data")
	}
}
