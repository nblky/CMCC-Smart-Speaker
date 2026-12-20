// SPDX-License-Identifier: GPL-2.0-only
// Fixed-layout CMCC-S1 service bundle. Only the host builds bundles. The
// verifier uses an externally supplied public key and a trusted local gateway.
package service

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const magic = "CMCC-S1-SERVICE\x01"
const maxManifest = 4096
const maxUI = 96 << 10

// This allowlist also fixes order, type, permissions and destination. There
// are no package-provided scripts, arbitrary filenames or link entries.
var layout = [...]struct {
	name  string
	mode  os.FileMode
	limit int
}{
	{"cmcc-sserverd", 0755, 1 << 20},
	{"ui/index.html", 0644, maxUI},
	{"ui/app.js.gz", 0644, maxUI},
	{"ui/style.css.gz", 0644, maxUI},
	{"ui/speaker.svg", 0644, maxUI},
	{"ui/LICENSE.vue", 0644, 8192},
}

type entry struct {
	Name   string `json:"name"`
	Mode   uint32 `json:"mode"`
	Size   int    `json:"bytes"`
	Digest string `json:"sha256"`
}

type Manifest struct {
	Board    string  `json:"board"`
	Arch     string  `json:"arch"`
	Gateway  string  `json:"gatewaySHA256"`
	API      int     `json:"apiMajor"`
	Version  string  `json:"version"`
	Sequence uint64  `json:"sequence"`
	Key      string  `json:"keyId"`
	Files    []entry `json:"files"`
}

func Digest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func ReadRegular(path string, limit int) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() < 1 || info.Size() > int64(limit) {
		return nil, fmt.Errorf("invalid file: %s", path)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, int64(limit)+1))
	if err != nil || len(data) != int(info.Size()) {
		return nil, fmt.Errorf("incomplete file: %s", path)
	}
	return data, nil
}

func GatewayDigest(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(f, 32<<20+1))
	if err != nil || n == 0 || n > 32<<20 {
		return "", errors.New("invalid gateway binary")
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func checkManifest(m Manifest, pub ed25519.PublicKey, gateway string, floor uint64) error {
	if m.Board != "cmcc-s1" || m.Arch != "aarch64" || m.API != 1 || len(gateway) != 64 || m.Gateway != gateway || m.Key != Digest(pub) {
		return errors.New("incompatible board, gateway, API or signing key")
	}
	if m.Sequence <= floor || len(m.Version) == 0 || len(m.Version) > 64 || strings.Trim(m.Version, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789.+-_") != "" {
		return errors.New("invalid service version or stale sequence")
	}
	if len(m.Files) != len(layout) {
		return errors.New("incomplete component list")
	}
	total := 0
	for i, item := range m.Files {
		spec := layout[i]
		if item.Name != spec.name || item.Mode != uint32(spec.mode) || item.Size < 1 || item.Size > spec.limit || len(item.Digest) != 64 {
			return fmt.Errorf("invalid component %d", i)
		}
		if i > 0 && i < len(layout)-1 {
			total += item.Size
		}
	}
	if total > maxUI {
		return errors.New("UI exceeds S1 budget")
	}
	return nil
}

func checkELF(data []byte) error {
	// ELF64, little endian, executable or PIE, EM_AARCH64.
	if len(data) < 64 || !bytes.Equal(data[:7], []byte("\x7fELF\x02\x01\x01")) ||
		(binary.LittleEndian.Uint16(data[16:]) != 2 && binary.LittleEndian.Uint16(data[16:]) != 3) || binary.LittleEndian.Uint16(data[18:]) != 183 {
		return errors.New("expected an AArch64 service executable")
	}
	return nil
}

func Pack(key ed25519.PrivateKey, gateway, version string, sequence uint64, rust, ui string) ([]byte, error) {
	pub := key.Public().(ed25519.PublicKey)
	m := Manifest{Board: "cmcc-s1", Arch: "aarch64", Gateway: gateway, API: 1, Version: version, Sequence: sequence, Key: Digest(pub)}
	var payload bytes.Buffer
	for i, spec := range layout {
		path := rust
		if i != 0 {
			path = filepath.Join(ui, filepath.Base(spec.name))
		}
		data, err := ReadRegular(path, spec.limit)
		if err != nil {
			return nil, err
		}
		if i == 0 {
			if err := checkELF(data); err != nil {
				return nil, err
			}
		}
		m.Files = append(m.Files, entry{spec.name, uint32(spec.mode), len(data), Digest(data)})
		payload.Write(data)
	}
	if err := checkManifest(m, pub, gateway, 0); err != nil {
		return nil, err
	}
	raw, err := json.Marshal(m)
	if err != nil || len(raw) > maxManifest {
		return nil, errors.New("service manifest is too large")
	}
	header := binary.BigEndian.AppendUint32([]byte(magic), uint32(len(raw)))
	header = append(header, raw...)
	header = append(header, ed25519.Sign(key, header)...)
	return append(header, payload.Bytes()...), nil
}

// Do not publish or execute the staging directory before success. The parent
// is chosen by the trusted caller. On failure only a newly created slot is removed.
func Verify(r io.Reader, pub ed25519.PublicKey, gateway string, floor uint64, dest string) (Manifest, error) {
	var m Manifest
	if len(pub) != ed25519.PublicKeySize {
		return m, errors.New("invalid trusted public key")
	}
	header := make([]byte, len(magic)+4)
	if _, err := io.ReadFull(r, header); err != nil || string(header[:len(magic)]) != magic {
		return m, errors.New("invalid bundle format")
	}
	size := binary.BigEndian.Uint32(header[len(magic):])
	if size == 0 || size > maxManifest {
		return m, errors.New("invalid manifest size")
	}
	raw := make([]byte, size)
	sig := make([]byte, ed25519.SignatureSize)
	if _, err := io.ReadFull(r, raw); err != nil {
		return m, err
	}
	if _, err := io.ReadFull(r, sig); err != nil {
		return m, err
	}
	if !ed25519.Verify(pub, append(header, raw...), sig) {
		return m, errors.New("untrusted service signature")
	}
	if err := json.Unmarshal(raw, &m); err != nil {
		return m, err
	}
	canonical, err := json.Marshal(m)
	if err != nil || !bytes.Equal(canonical, raw) {
		return m, errors.New("invalid manifest encoding")
	}
	if err := checkManifest(m, pub, gateway, floor); err != nil {
		return m, err
	}
	ok := false
	if dest != "" {
		if err := os.Mkdir(dest, 0700); err != nil {
			return m, err
		}
		defer func() {
			if !ok {
				os.RemoveAll(dest)
			}
		}()
		if err := os.Mkdir(filepath.Join(dest, "ui"), 0755); err != nil {
			return m, err
		}
	}
	for i, item := range m.Files {
		h := sha256.New()
		var out io.Writer = h
		var f *os.File
		if dest != "" {
			f, err = os.OpenFile(filepath.Join(dest, layout[i].name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
			if err != nil {
				return m, err
			}
			out = io.MultiWriter(h, f)
		}
		limited := &io.LimitedReader{R: r, N: int64(item.Size)}
		if i == 0 {
			var prefix [64]byte
			_, err = io.ReadFull(limited, prefix[:])
			if err == nil {
				err = checkELF(prefix[:])
			}
			if err == nil {
				_, err = out.Write(prefix[:])
			}
		}
		if err == nil {
			_, err = io.Copy(out, limited)
		}
		if f != nil {
			err = errors.Join(err, f.Close())
		}
		if err != nil || limited.N != 0 || hex.EncodeToString(h.Sum(nil)) != item.Digest {
			return m, fmt.Errorf("invalid payload for %s", item.Name)
		}
	}
	if n, err := io.ReadFull(r, make([]byte, 1)); n != 0 || err != io.EOF {
		return m, errors.New("trailing data or read failure")
	}
	if dest != "" {
		for _, spec := range layout {
			if err := os.Chmod(filepath.Join(dest, spec.name), spec.mode); err != nil {
				return m, err
			}
		}
	}
	ok = true
	return m, nil
}
