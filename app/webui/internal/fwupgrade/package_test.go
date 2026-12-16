// SPDX-License-Identifier: GPL-2.0-only
package fwupgrade

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"io"
	"strings"
	"testing"
)

func TestModelIsolation(t *testing.T) {
	formats := map[string]string{Model: Format, "CMCC-SL1": SL1Format, MiniS1Model: MiniS1Format}
	image := Image{Bytes: 0x1f000, SHA256: strings.Repeat("0", 64)}
	for model, format := range formats {
		var buf bytes.Buffer
		gz := gzip.NewWriter(&buf)
		tw := tar.NewWriter(gz)
		manifest, err := json.Marshal(Manifest{Model: model, Format: format, Kernel: "7.3.8", Version: "2026.12.0-dev", Boot: image, System: image})
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(manifest)
		for i, data := range [][]byte{manifest, []byte(hex.EncodeToString(sum[:]))} {
			if err := tw.WriteHeader(&tar.Header{Name: []string{"manifest.json", "manifest.sha256"}[i], Mode: 0600, Size: int64(len(data))}); err != nil {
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
		for board := range formats {
			_, err := openModel(bytes.NewReader(buf.Bytes()), board)
			if (err == nil) != (model == board) {
				t.Fatalf("%s on %s: %v", model, board, err)
			}
		}
	}
}

func TestPackageRejectsDamageAndLayoutMismatch(t *testing.T) {
	digest := func(data []byte) string {
		sum := sha256.Sum256(data)
		return hex.EncodeToString(sum[:])
	}
	for _, fault := range []string{"none", "checksum", "old-format", "oversize", "misaligned", "wrong-ubifs", "recovery-as-boot", "system", "boot", "trailer", "truncated"} {
		t.Run(fault, func(t *testing.T) {
			sys, boot := make([]byte, 0x1f000), make([]byte, 2048)
			for off, n := range map[int]uint32{0: 0x06101831, 20: 6, 32: 2048, 36: 0x1f000, 40: 1, 44: 740} {
				binary.LittleEndian.PutUint32(sys[off:], n)
			}
			copy(boot, "ANDROID!")
			binary.LittleEndian.PutUint32(boot[8:], 1)
			binary.LittleEndian.PutUint32(boot[36:], 2048)
			copy(boot[64:], "console=ttyAML0 root=ubi0:rootfs ro")
			if fault == "wrong-ubifs" {
				binary.LittleEndian.PutUint32(sys[44:], 581)
			}
			if fault == "recovery-as-boot" {
				binary.LittleEndian.PutUint32(boot[16:], 2048)
			}
			m := Manifest{Model: Model, Format: Format, Version: "test", Kernel: "7.3.8", System: Image{int64(len(sys)), digest(sys)}, Boot: Image{int64(len(boot)), digest(boot)}}
			switch fault {
			case "old-format":
				m.Format = "cmcc-s1-sysupgrade-v2"
			case "oversize":
				m.System.Bytes = SystemLimit + 0x1f000
			case "misaligned":
				m.Boot.Bytes--
			case "system":
				sys[100]++
			case "boot":
				boot[1000]++
			}
			raw, err := json.Marshal(m)
			if err != nil {
				t.Fatal(err)
			}
			sum := []byte(digest(raw))
			if fault == "checksum" {
				sum[0] ^= 1
			}
			var b bytes.Buffer
			gz := gzip.NewWriter(&b)
			tw := tar.NewWriter(gz)
			for i, data := range [][]byte{raw, sum, sys, boot} {
				name := []string{"manifest.json", "manifest.sha256", "system.ubifs", "boot.img"}[i]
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
			if fault == "trailer" {
				b.WriteByte(1)
			}
			if fault == "truncated" {
				b.Truncate(b.Len() - 1)
			}
			p, err := Open(&b)
			if err == nil {
				if p.Manifest.ID != digest(raw) {
					t.Fatal("wrong confirmation ID")
				}
				err = p.Walk(nil, nil)
			}
			if (fault == "none") != (err == nil) {
				t.Fatalf("unexpected verification result: %v", err)
			}
		})
	}
}

func TestMiniRecoveryIsNotANormalKernel(t *testing.T) {
	if VerifyMiniS1Recovery([]byte("short")) == nil {
		t.Fatal("accepted short Recovery")
	}
	if _, err := OpenMiniS1(io.LimitReader(strings.NewReader("invalid"), 2)); err == nil {
		t.Fatal("invalid gzip")
	}
}
