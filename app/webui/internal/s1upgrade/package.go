// SPDX-License-Identifier: GPL-2.0-only
package s1upgrade

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"strings"
)

const (
	Format      = "cmcc-s1-sysupgrade-v2"
	Model       = "CMCC-S1"
	BootLimit   = 15 << 20
	SystemLimit = 740 * 0x1f000
	UploadLimit = 110 << 20
	PublicKey   = "/etc/cmcc-s1-upgrade.pub"
	StagedPath  = "/run/cmcc-s1-data/cmcc-s1-update"
)

type Image struct {
	Bytes  int64  `json:"bytes"`
	SHA256 string `json:"sha256"`
}

type Manifest struct {
	Format  string `json:"format"`
	Model   string `json:"model"`
	Version string `json:"version"`
	Kernel  string `json:"kernel"`
	System  Image  `json:"system"`
	Boot    Image  `json:"boot"`
	ID      string `json:"-"`
}

const SL1Format = "cmcc-sl1-ab-v1"
const SL1PublicKey = "/etc/cmcc-sl1-upgrade.pub"
const SL1BootLimit = 0x5c0000
const SL1SystemLimit = 336 * 126976

const MiniS1Model = "MINI-S1"
const MiniS1Format = "cmcc-mini-s1-recovery-v1"
const MiniS1PublicKey = "/etc/cmcc-mini-s1-upgrade.pub"
const MiniS1BootLimit = 8 << 20
const MiniS1SystemLimit = 581 * 126976
const MiniS1RAMUploadLimit = 48 << 20

type Package struct {
	Manifest Manifest
	tar      *tar.Reader
	gzip     *gzip.Reader
	input    *bufio.Reader
}

// Open validates the release signature before exposing any image.
func Open(r io.Reader, key []byte) (*Package, error) {
	return openModel(r, key, Model)
}

func OpenSL1(r io.Reader, key []byte) (*Package, error) {
	return openModel(r, key, "CMCC-SL1")
}

func OpenMiniS1(r io.Reader, key []byte) (*Package, error) {
	return openModel(r, key, MiniS1Model)
}

func openModel(r io.Reader, key []byte, model string) (*Package, error) {
	if len(key) != ed25519.PublicKeySize {
		return nil, errors.New("upgrade public key unavailable")
	}
	input := bufio.NewReader(r)
	gz, err := gzip.NewReader(input)
	if err != nil {
		return nil, fmt.Errorf("invalid gzip upgrade package: %w", err)
	}
	gz.Multistream(false)
	p := &Package{tar: tar.NewReader(gz), gzip: gz, input: input}
	raw, err := p.smallEntry("manifest.json", 4096)
	if err != nil {
		return nil, err
	}
	signature, err := p.smallEntry("manifest.sig", ed25519.SignatureSize)
	if err != nil {
		return nil, err
	}
	if !ed25519.Verify(key, raw, signature) {
		return nil, errors.New("firmware signature verification failed")
	}
	m := &p.Manifest
	format := Format
	sysLimit, sysAlign, bootLimit, bootAlign := int64(SystemLimit), int64(0x1f000), int64(BootLimit), int64(2048)
	switch model {
	case "CMCC-SL1":
		format = SL1Format
		sysLimit, sysAlign, bootLimit, bootAlign = SL1SystemLimit, 1, SL1BootLimit, 1
	case MiniS1Model:
		format = MiniS1Format
		sysLimit, bootLimit, bootAlign = MiniS1SystemLimit, MiniS1BootLimit, 1
	}
	if json.Unmarshal(raw, m) != nil || m.Format != format || m.Model != model {
		return nil, errors.New("firmware package is for a different model or format")
	}
	if len(m.Version) > 64 || strings.TrimSpace(m.Version) == "" ||
		len(m.Kernel) > 64 || strings.TrimSpace(m.Kernel) == "" {
		return nil, errors.New("invalid firmware or kernel version")
	}
	if err := validImage("system.ubifs", m.System, sysLimit, sysAlign); err != nil {
		return nil, err
	}
	if err := validImage("boot.img", m.Boot, bootLimit, bootAlign); err != nil {
		return nil, err
	}
	id := sha256.Sum256(raw)
	m.ID = hex.EncodeToString(id[:])
	return p, nil
}

func validImage(name string, image Image, maximum, alignment int64) error {
	digest, err := hex.DecodeString(image.SHA256)
	if err != nil || len(digest) != sha256.Size ||
		image.Bytes <= 0 || image.Bytes > maximum || image.Bytes%alignment != 0 {
		return fmt.Errorf("invalid size or SHA-256 for %s", name)
	}
	return nil
}

func (p *Package) smallEntry(name string, limit int64) ([]byte, error) {
	h, err := p.tar.Next()
	if err != nil || h.Name != name || h.Typeflag != tar.TypeReg || h.Size <= 0 || h.Size > limit {
		return nil, fmt.Errorf("invalid %s entry", name)
	}
	return io.ReadAll(p.tar)
}

type ApplyImage func(Image, io.Reader) error

// Walk verifies both checksums. When callbacks are supplied, the caller must
// verify the full package before arming a candidate for boot.
func (p *Package) Walk(system, boot ApplyImage) error {
	systemName, bootName := p.Manifest.ImageNames()
	if err := p.image(systemName, p.Manifest.System, system); err != nil {
		return err
	}
	if err := p.image(bootName, p.Manifest.Boot, boot); err != nil {
		return err
	}
	if _, err := p.tar.Next(); err != io.EOF {
		return errors.New("unexpected entry after firmware images")
	}
	padding, err := io.ReadAll(io.LimitReader(p.gzip, 10241))
	if err != nil || len(padding) > 10240 || len(bytes.Trim(padding, "\x00")) != 0 {
		return errors.New("invalid upgrade archive trailer")
	}
	if _, err := p.input.ReadByte(); err != io.EOF {
		return errors.New("unexpected data after gzip stream")
	}
	return p.gzip.Close()
}

func (m Manifest) ImageNames() (system, boot string) {
	switch m.Model {
	case "CMCC-SL1":
		return "rootfs.squashfs", "boot.itb"
	case MiniS1Model:
		return "system.ubifs", "kernel.uImage"
	default:
		return "system.ubifs", "boot.img"
	}
}

func (p *Package) image(name string, image Image, apply ApplyImage) error {
	header, err := p.tar.Next()
	if err != nil || header.Name != name || header.Typeflag != tar.TypeReg || header.Size != image.Bytes {
		return fmt.Errorf("invalid %s entry", name)
	}
	var headerBytes [64]byte
	prefix := headerBytes[:48]
	if name == "kernel.uImage" {
		prefix = headerBytes[:]
	}
	if _, err := io.ReadFull(p.tar, prefix); err != nil {
		return fmt.Errorf("incomplete %s header: %w", name, err)
	}
	if name == "rootfs.squashfs" {
		if string(prefix[:4]) != "hsqs" || binary.LittleEndian.Uint16(prefix[28:30]) != 4 {
			return errors.New("invalid SL1 SquashFS superblock")
		}
	} else if name == "boot.itb" {
		if binary.BigEndian.Uint32(prefix[:4]) != 0xd00dfeed || int64(binary.BigEndian.Uint32(prefix[4:8])) != image.Bytes {
			return errors.New("invalid SL1 FIT header")
		}
	} else if name == "system.ubifs" {
		if binary.LittleEndian.Uint32(prefix[:4]) != 0x06101831 || prefix[20] != 6 ||
			binary.LittleEndian.Uint32(prefix[32:36]) != 2048 ||
			binary.LittleEndian.Uint32(prefix[36:40]) != 0x1f000 {
			return errors.New("invalid UBIFS superblock")
		}
	} else if name == "kernel.uImage" {
		if err := checkMiniS1BootHeader(prefix, image.Bytes); err != nil {
			return err
		}
	} else if string(prefix[:8]) != "ANDROID!" ||
		binary.LittleEndian.Uint32(prefix[8:12]) == 0 ||
		binary.LittleEndian.Uint32(prefix[36:40]) != 2048 {
		return errors.New("invalid CMCC-S1 Android boot header")
	}
	digest := sha256.New()
	var data io.Reader = p.tar
	dataCRC := crc32.NewIEEE()
	if name == "kernel.uImage" {
		data = io.TeeReader(data, dataCRC)
	}
	payload := io.TeeReader(io.MultiReader(bytes.NewReader(prefix), data), digest)
	if apply != nil {
		if err := apply(image, payload); err != nil {
			return err
		}
	}
	if _, err := io.Copy(io.Discard, payload); err != nil {
		return fmt.Errorf("incomplete %s: %w", name, err)
	}
	if !strings.EqualFold(hex.EncodeToString(digest.Sum(nil)), image.SHA256) {
		return fmt.Errorf("%s SHA-256 mismatch", name)
	}
	if name == "kernel.uImage" && dataCRC.Sum32() != binary.BigEndian.Uint32(prefix[24:28]) {
		return errors.New("MINI-S1 kernel payload CRC mismatch")
	}
	return nil
}

func checkMiniS1BootHeader(header []byte, size int64) error {
	be := binary.BigEndian
	if be.Uint32(header[0:4]) != 0x27051956 || int64(be.Uint32(header[12:16])) != size-64 || size <= 64 ||
		be.Uint32(header[16:20]) != 0x81f00000 || be.Uint32(header[20:24]) != 0x81f00000 ||
		!bytes.Equal(header[28:32], []byte{5, 5, 2, 0}) { // Linux, MIPS, kernel, no outer compression
		return errors.New("invalid MINI-S1 legacy uImage header")
	}
	checksum := be.Uint32(header[4:8])
	var checked [64]byte
	copy(checked[:], header)
	clear(checked[4:8])
	if crc32.ChecksumIEEE(checked[:]) != checksum {
		return errors.New("MINI-S1 kernel header CRC mismatch")
	}
	return nil
}

func Verify(r io.Reader, key []byte) (Manifest, error) {
	p, err := Open(r, key)
	if err != nil {
		return Manifest{}, err
	}
	return p.Manifest, p.Walk(nil, nil)
}
