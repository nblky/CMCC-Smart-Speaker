// SPDX-License-Identifier: GPL-2.0-only
package service

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func fixtures(t *testing.T) (string, ed25519.PrivateKey, []byte, string) {
	t.Helper()
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "ui"), 0755); err != nil {
		t.Fatal(err)
	}
	for i, s := range layout {
		content := []byte(s.name)
		if i == 0 {
			content = make([]byte, 64)
			copy(content, "\x7fELF\x02\x01\x01")
			content[16] = 2
			content[18] = 183
		}
		if err := os.WriteFile(filepath.Join(root, s.name), content, s.mode); err != nil {
			t.Fatal(err)
		}
	}
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	web := Digest([]byte("S1 gateway"))
	data, err := Pack(key, web, "0.1.6-test", 17, filepath.Join(root, layout[0].name), filepath.Join(root, "ui"))
	if err != nil {
		t.Fatal(err)
	}
	return root, key, data, web
}

func TestVerifiedStage(t *testing.T) {
	root, key, data, web := fixtures(t)
	pub := key.Public().(ed25519.PublicKey)
	dest := filepath.Join(root, "slot")
	m, err := Verify(bytes.NewReader(data), pub, web, 16, dest)
	if err != nil || m.Sequence != 17 {
		t.Fatal(m, err)
	}
	if _, err = Verify(bytes.NewReader(data), pub, web, 16, dest); err == nil {
		t.Fatal("overwrote existing slot")
	}
	for _, s := range layout {
		info, err := os.Stat(filepath.Join(dest, s.name))
		if err != nil || info.Mode().Perm() != s.mode {
			t.Fatal(s.name, err)
		}
		input, _ := os.ReadFile(filepath.Join(root, s.name))
		output, err := os.ReadFile(filepath.Join(dest, s.name))
		if err != nil || !bytes.Equal(input, output) {
			t.Fatal(s.name, err)
		}
	}
}

func TestRejectInvalidBundles(t *testing.T) {
	root, key, data, web := fixtures(t)
	pub := key.Public().(ed25519.PublicKey)
	dest := filepath.Join(root, "slot")
	reject := func(b []byte, pub ed25519.PublicKey, web string, floor uint64) {
		t.Helper()
		if _, err := Verify(bytes.NewReader(b), pub, web, floor, dest); err == nil {
			t.Fatal("accepted invalid package")
		}
		if _, err := os.Stat(dest); !os.IsNotExist(err) {
			t.Fatal("left staging data")
		}
	}
	reject(data, pub, web, 17)
	reject(data, pub, web, 99)
	reject(data, pub, Digest([]byte("other gateway")), 0)
	other, _, _ := ed25519.GenerateKey(rand.Reader)
	reject(data, other, web, 0)
	reject(append(bytes.Clone(data), 0), pub, web, 0)
	end := len(magic) + 4 + int(binary.BigEndian.Uint32(data[len(magic):]))
	for _, i := range []int{0, len(magic), len(magic) + 4, end - 1, end, end + 63, end + 64, len(data) - 1} {
		reject(data[:i], pub, web, 0)
		bad := bytes.Clone(data)
		bad[i] ^= 1
		reject(bad, pub, web, 0)
	}
	for _, mutate := range []func(*Manifest){
		func(m *Manifest) { m.Board = "cmcc-sl1" }, func(m *Manifest) { m.Arch = "mips" }, func(m *Manifest) { m.API++ },
		func(m *Manifest) { m.Files[0].Name = "../cmcc-sserverd" }, func(m *Manifest) { m.Files[1] = m.Files[2] },
		func(m *Manifest) { m.Files[0].Mode = 04755 }, func(m *Manifest) { m.Files[2].Size = maxUI },
		func(m *Manifest) { m.Files = m.Files[:5] }, func(m *Manifest) { m.Sequence = 0 },
	} {
		var m Manifest
		if err := json.Unmarshal(data[len(magic)+4:end], &m); err != nil {
			t.Fatal(err)
		}
		mutate(&m)
		raw, _ := json.Marshal(m)
		b := binary.BigEndian.AppendUint32([]byte(magic), uint32(len(raw)))
		b = append(b, raw...)
		b = append(b, ed25519.Sign(key, b)...)
		b = append(b, data[end+64:]...)
		reject(b, pub, web, 0)
	}
}

func TestCommitRequiresConfirmedBytesAndFreshSequence(t *testing.T) {
	root, key, data, web := fixtures(t)
	pub := key.Public().(ed25519.PublicKey)
	store := filepath.Join(root, "store")
	if err := os.Mkdir(store, 0700); err != nil {
		t.Fatal(err)
	}
	install := func(raw []byte, id string, success bool) {
		t.Helper()
		_, err := Commit(store, bytes.NewReader(raw), id, pub, web, 10)
		if (err == nil) != success {
			t.Fatal(err)
		}
		if _, err := os.Lstat(filepath.Join(store, ".pending")); !os.IsNotExist(err) {
			t.Fatal("partial files")
		}
	}
	expect := func(want []byte) {
		t.Helper()
		got, err := os.ReadFile(filepath.Join(store, "current.pkg"))
		if err != nil || !bytes.Equal(got, want) {
			t.Fatal("commit point changed", err)
		}
	}
	install(data, Digest(data), true)
	expect(data)
	next, err := Pack(key, web, "0.1.7-test", 18, filepath.Join(root, layout[0].name), filepath.Join(root, "ui"))
	if err != nil {
		t.Fatal(err)
	}
	install(next, Digest(data), false)
	install(next[:len(next)-8], Digest(next), false)
	install(data, Digest(data), false)
	if err := os.WriteFile(filepath.Join(store, ".pending"), next[:50], 0600); err != nil {
		t.Fatal(err)
	}
	expect(data)
	install(next, Digest(next), true)
	install(data, Digest(data), false)
	expect(next)
}
