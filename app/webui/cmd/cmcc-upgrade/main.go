// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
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

func main() {
	err := command(os.Args[1:])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func command(args []string) error {
	switch {
	case len(args) == 6 && (args[0] == "pack" || args[0] == "pack-sl1" || args[0] == "pack-mini-s1"):
		return pack(args[1:], args[0])
	case len(args) == 2 && (args[0] == "verify" || args[0] == "verify-sl1" || args[0] == "verify-mini-s1"):
		f, err := os.Open(args[1])
		if err != nil {
			return err
		}
		defer f.Close()
		open := fwupgrade.Open
		switch args[0] {
		case "verify-sl1":
			open = fwupgrade.OpenSL1
		case "verify-mini-s1":
			open = fwupgrade.OpenMiniS1
		}
		p, err := open(f)
		if err != nil {
			return err
		}
		if err := p.Walk(nil, nil); err != nil {
			return err
		}
		m := p.Manifest
		fmt.Printf("Verified %s firmware %s (Linux %s)\n", m.Model, m.Version, m.Kernel)
		return nil
	case len(args) == 1 && (args[0] == "label" || args[0] == "label-mini-s1"):
		if args[0] == "label-mini-s1" {
			fmt.Println(fwupgrade.MiniS1RecoveryLabel)
		} else {
			fmt.Println(fwupgrade.RecoveryLabel)
		}
		return nil
	case len(args) == 1 && args[0] == "install":
		return install(false)
	case len(args) == 1 && args[0] == "install-mini-s1":
		return install(true)
	case len(args) == 1 && args[0] == "serve-mini-s1-installer":
		return serveMiniS1Installer()
	case len(args) == 1 && args[0] == "serve-mini-s1":
		return serveMiniS1Recovery()
	default:
		return errors.New("usage: cmcc-upgrade pack|pack-sl1|pack-mini-s1 VERSION KERNEL SYSTEM-IMAGE BOOT-IMAGE OUTPUT | verify|verify-sl1|verify-mini-s1 PACKAGE | label|label-mini-s1 | install|install-mini-s1")
	}
}

func pack(args []string, variant string) error {
	system, err := os.Open(args[2])
	if err != nil {
		return err
	}
	defer system.Close()
	boot, err := os.Open(args[3])
	if err != nil {
		return err
	}
	defer boot.Close()
	m := fwupgrade.Manifest{Format: fwupgrade.Format, Model: fwupgrade.Model, Version: args[0], Kernel: args[1]}
	open := fwupgrade.Open
	switch variant {
	case "pack-sl1":
		m.Format, m.Model, open = fwupgrade.SL1Format, "CMCC-SL1", fwupgrade.OpenSL1
	case "pack-mini-s1":
		m.Format, m.Model, open = fwupgrade.MiniS1Format, fwupgrade.MiniS1Model, fwupgrade.OpenMiniS1
	}
	if m.System, err = imageInfo(system); err != nil {
		return err
	}
	if m.Boot, err = imageInfo(boot); err != nil {
		return err
	}

	tmp, err := os.CreateTemp(filepath.Dir(args[4]), ".cmcc-upgrade-")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	if err := archive(tmp, m, system, boot); err != nil {
		return err
	}
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		return err
	}
	p, err := open(tmp)
	if err != nil {
		return err
	}
	if err := p.Walk(nil, nil); err != nil {
		return err
	}
	if variant == "pack-mini-s1" {
		info, err := tmp.Stat()
		if err != nil {
			return err
		}
		if info.Size() > fwupgrade.MiniS1RAMUploadLimit {
			return fmt.Errorf("CMCC-MINI S1I firmware archive exceeds the %d MiB USB recovery upload capacity", fwupgrade.MiniS1RAMUploadLimit>>20)
		}
	}
	if err := tmp.Chmod(0644); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), args[4])
}

func imageInfo(file *os.File) (fwupgrade.Image, error) {
	hash := sha256.New()
	size, err := io.Copy(hash, file)
	if err != nil {
		return fwupgrade.Image{}, err
	}
	_, err = file.Seek(0, io.SeekStart)
	return fwupgrade.Image{Bytes: size, SHA256: hex.EncodeToString(hash.Sum(nil))}, err
}

func archive(out io.Writer, m fwupgrade.Manifest, system, boot io.Reader) error {
	raw, err := json.Marshal(m)
	if err != nil {
		return err
	}
	sum := sha256.Sum256(raw)
	checksum := []byte(hex.EncodeToString(sum[:]))
	gz, err := gzip.NewWriterLevel(out, gzip.BestSpeed)
	if err != nil {
		return err
	}
	archive := tar.NewWriter(gz)
	systemName, bootName := m.ImageNames()
	for _, entry := range []struct {
		name   string
		size   int64
		reader io.Reader
	}{
		{"manifest.json", int64(len(raw)), bytes.NewReader(raw)},
		{"manifest.sha256", int64(len(checksum)), bytes.NewReader(checksum)},
		{systemName, m.System.Bytes, system},
		{bootName, m.Boot.Bytes, boot},
	} {
		if err := archive.WriteHeader(&tar.Header{Name: entry.name, Size: entry.size, Mode: 0644, Format: tar.FormatUSTAR}); err != nil {
			return err
		}
		if _, err = io.Copy(archive, entry.reader); err != nil {
			return err
		}
	}
	if err := archive.Close(); err != nil {
		return err
	}
	return gz.Close()
}
