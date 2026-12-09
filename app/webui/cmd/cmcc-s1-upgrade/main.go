// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"archive/tar"
	"compress/gzip"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"cmcc-sl1/webui/internal/s1upgrade"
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
	case len(args) == 2 && args[0] == "keygen":
		return keygen(args[1])
	case len(args) == 7 && args[0] == "pack":
		return pack(args[1:])
	case len(args) == 3 && args[0] == "verify":
		f, err := os.Open(args[2])
		if err != nil {
			return err
		}
		defer f.Close()
		key, err := os.ReadFile(args[1])
		if err != nil {
			return err
		}
		m, err := s1upgrade.Verify(f, key)
		if err != nil {
			return err
		}
		fmt.Printf("Verified %s firmware %s (Linux %s)\n", m.Model, m.Version, m.Kernel)
		return nil
	case len(args) == 2 && args[0] == "label":
		key, err := os.ReadFile(args[1])
		if err != nil {
			return err
		}
		if len(key) != ed25519.PublicKeySize {
			return errors.New("invalid public key")
		}
		fmt.Println(s1upgrade.RecoveryLabel(key))
		return nil
	case len(args) == 1 && args[0] == "install":
		return install()
	default:
		return errors.New("usage: cmcc-s1-upgrade keygen KEY-DIR | pack KEY-DIR VERSION KERNEL SYSTEM.UBIFS BOOT.IMG OUTPUT | verify PUBLIC-KEY PACKAGE | label PUBLIC-KEY | install")
	}
}

func keygen(dir string) error {
	if err := os.Mkdir(dir, 0700); err != nil {
		return err
	}
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "private"), private, 0600); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "public"), public, 0644)
}

func pack(args []string) error {
	private, err := os.ReadFile(filepath.Join(args[0], "private"))
	if err != nil {
		return err
	}
	if len(private) != ed25519.PrivateKeySize {
		return errors.New("invalid Ed25519 private key")
	}
	system, err := os.Open(args[3])
	if err != nil {
		return err
	}
	defer system.Close()
	boot, err := os.Open(args[4])
	if err != nil {
		return err
	}
	defer boot.Close()
	m := s1upgrade.Manifest{Format: s1upgrade.Format, Model: s1upgrade.Model, Version: args[1], Kernel: args[2]}
	if m.System, err = imageInfo(system); err != nil {
		return err
	}
	if m.Boot, err = imageInfo(boot); err != nil {
		return err
	}

	tmp, err := os.CreateTemp(filepath.Dir(args[5]), ".cmcc-s1-upgrade-")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	if err := archive(tmp, m, private, system, boot); err != nil {
		return err
	}
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		return err
	}
	if _, err := s1upgrade.Verify(tmp, ed25519.PrivateKey(private).Public().(ed25519.PublicKey)); err != nil {
		return err
	}
	if err := tmp.Chmod(0644); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), args[5])
}

func imageInfo(file *os.File) (s1upgrade.Image, error) {
	hash := sha256.New()
	size, err := io.Copy(hash, file)
	if err != nil {
		return s1upgrade.Image{}, err
	}
	_, err = file.Seek(0, io.SeekStart)
	return s1upgrade.Image{Bytes: size, SHA256: hex.EncodeToString(hash.Sum(nil))}, err
}

func archive(out io.Writer, m s1upgrade.Manifest, key ed25519.PrivateKey, system, boot io.Reader) error {
	raw, err := json.Marshal(m)
	if err != nil {
		return err
	}
	signature := ed25519.Sign(key, raw)
	gz, err := gzip.NewWriterLevel(out, gzip.BestSpeed)
	if err != nil {
		return err
	}
	archive := tar.NewWriter(gz)
	for _, entry := range []struct {
		name   string
		size   int64
		reader io.Reader
	}{
		{"manifest.json", int64(len(raw)), nil},
		{"manifest.sig", int64(len(signature)), nil},
		{"system.ubifs", m.System.Bytes, system},
		{"boot.img", m.Boot.Bytes, boot},
	} {
		if err := archive.WriteHeader(&tar.Header{Name: entry.name, Size: entry.size, Mode: 0644, Format: tar.FormatUSTAR}); err != nil {
			return err
		}
		switch entry.name {
		case "manifest.json":
			_, err = archive.Write(raw)
		case "manifest.sig":
			_, err = archive.Write(signature)
		default:
			_, err = io.Copy(archive, entry.reader)
		}
		if err != nil {
			return err
		}
	}
	if err := archive.Close(); err != nil {
		return err
	}
	return gz.Close()
}
