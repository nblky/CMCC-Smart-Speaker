// SPDX-License-Identifier: GPL-2.0-only
// Offline CMCC-S1 bundle builder and verifier. It cannot switch a running
// service or write a trust store. Commit only persists the confirmed package.
package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"flag"
	"fmt"
	"os"

	"cmcc-speaker/webui/internal/service"
)

func create(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err = errors.Join(err, f.Close()); err != nil {
		os.Remove(path)
	}
	return err
}

func run(args []string) error {
	if len(args) < 1 {
		return errors.New("expected pack, fixture, verify or commit")
	}
	mode := args[0]
	fs := flag.NewFlagSet(mode, flag.ContinueOnError)
	web := fs.String("gateway", "", "trusted S1 cmcc-web binary")
	bundle := fs.String("bundle", "", "service package path")
	var dest, pubfile, seedfile, rust, ui, version, store, id, successor string
	var floor, seq uint64
	switch mode {
	case "pack", "fixture":
		fs.StringVar(&rust, "rust", "", "ARM64 cmcc-sserverd executable")
		fs.StringVar(&ui, "ui", "", "precompiled Vue dist directory")
		fs.StringVar(&version, "version", "", "service release identifier")
		fs.Uint64Var(&seq, "sequence", 0, "positive monotonic release sequence")
		if mode == "fixture" {
			fs.StringVar(&successor, "test-successor", "", "optional second test package signed by the same disposable key")
			fs.StringVar(&pubfile, "test-public-out", "", "fresh public key file for a disposable test only")
		} else {
			fs.StringVar(&seedfile, "seed", "", "private Ed25519 seed file (raw 32 bytes, owner-only)")
		}
	case "verify", "commit":
		fs.StringVar(&pubfile, "public", "", "externally trusted raw Ed25519 public key file")
		if mode == "verify" {
			fs.StringVar(&dest, "stage", "", "optional fresh staging directory under a private parent")
		} else {
			fs.StringVar(&store, "store", "", "existing private service store")
			fs.StringVar(&id, "approved", "", "SHA-256 of the exact bundle approved after the health check")
		}
		fs.Uint64Var(&floor, "after", 0, "reject sequences less than or equal to this value")
	default:
		return errors.New("expected pack, fixture, verify or commit")
	}
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	if fs.NArg() != 0 || *bundle == "" || *web == "" {
		return errors.New("expected --bundle and --gateway, no positional arguments")
	}
	gateway, err := service.GatewayDigest(*web)
	if err != nil {
		return err
	}
	if mode == "verify" || mode == "commit" {
		hasFloor := false
		fs.Visit(func(f *flag.Flag) {
			if f.Name == "after" {
				hasFloor = true
			}
		})
		if !hasFloor {
			return errors.New("set --after to the trusted sequence floor")
		}
		pub, err := service.ReadRegular(pubfile, ed25519.PublicKeySize)
		if err != nil {
			return err
		}
		f, err := os.Open(*bundle)
		if err != nil {
			return err
		}
		defer f.Close()
		if mode == "commit" {
			if store == "" || len(id) != 64 {
				return errors.New("commit requires --store and --approved")
			}
			m, err := service.Commit(store, f, id, pub, gateway, floor)
			if err != nil {
				return err
			}
			fmt.Printf("Committed %s %s sequence=%d\n", m.Board, m.Version, m.Sequence)
			return nil
		}
		m, err := service.Verify(f, pub, gateway, floor, dest)
		if err != nil {
			return err
		}
		fmt.Printf("Verified %s %s sequence=%d files=%d\n", m.Board, m.Version, m.Sequence, len(m.Files))
		return nil
	}
	if ui == "" || rust == "" {
		return errors.New("set --rust and --ui")
	}
	var key ed25519.PrivateKey
	if mode == "fixture" {
		_, key, err = ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return err
		}
	} else {
		info, err := os.Lstat(seedfile)
		if err != nil || info.Mode().Perm()&0077 != 0 {
			return errors.New("expected owner-only seed file")
		}
		seed, err := service.ReadRegular(seedfile, ed25519.SeedSize)
		if err != nil || len(seed) != ed25519.SeedSize {
			return errors.New("invalid signing seed")
		}
		key = ed25519.NewKeyFromSeed(seed)
		clear(seed)
	}
	defer clear(key)
	data, err := service.Pack(key, gateway, version, seq, rust, ui)
	if err != nil {
		return err
	}
	pub := key.Public().(ed25519.PublicKey)
	if _, err = service.Verify(bytes.NewReader(data), pub, gateway, 0, ""); err != nil {
		return err
	}
	if mode == "fixture" {
		if err := create(pubfile, pub); err != nil {
			return err
		}
	}
	if err := create(*bundle, data); err != nil {
		if mode == "fixture" {
			os.Remove(pubfile)
		}
		return err
	}
	if successor != "" {
		next, err := service.Pack(key, gateway, version+"-next", seq+1, rust, ui)
		if err == nil {
			err = create(successor, next)
		}
		if err != nil {
			os.Remove(*bundle)
			os.Remove(pubfile)
			return err
		}
	}
	fmt.Printf("Built %s %s sequence=%d bytes=%d keyId=%s\n", mode, version, seq, len(data), service.Digest(pub))
	return nil
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
