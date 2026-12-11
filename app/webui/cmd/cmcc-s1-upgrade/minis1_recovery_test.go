package main

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cmcc-sl1/webui/internal/s1upgrade"
)

func TestMiniS1RecoveryInstallsOnlyConfirmedPackage(t *testing.T) {
	dir := t.TempDir()
	keys := filepath.Join(dir, "keys")
	if err := keygen(keys); err != nil {
		t.Fatal(err)
	}
	system := make([]byte, 0x1f000)
	binary.LittleEndian.PutUint32(system, 0x06101831)
	system[20] = 6
	binary.LittleEndian.PutUint32(system[32:], 2048)
	binary.LittleEndian.PutUint32(system[36:], 0x1f000)
	boot := make([]byte, 65)
	binary.BigEndian.PutUint32(boot, 0x27051956)
	binary.BigEndian.PutUint32(boot[12:], 1)
	binary.BigEndian.PutUint32(boot[16:], 0x81f00000)
	binary.BigEndian.PutUint32(boot[20:], 0x81f00000)
	binary.BigEndian.PutUint32(boot[24:], crc32.ChecksumIEEE(boot[64:]))
	copy(boot[28:], []byte{5, 5, 2, 0})
	binary.BigEndian.PutUint32(boot[4:], crc32.ChecksumIEEE(boot[:64]))
	systemFile, bootFile := filepath.Join(dir, "system"), filepath.Join(dir, "kernel")
	for filename, data := range map[string][]byte{systemFile: system, bootFile: boot} {
		if err := os.WriteFile(filename, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	archive := filepath.Join(dir, "upgrade.tar.gz")
	if err := pack([]string{keys, "test", "7.3.8", systemFile, bootFile, archive}, "pack-mini-s1"); err != nil {
		t.Fatal(err)
	}
	key, err := os.ReadFile(filepath.Join(keys, "public"))
	if err != nil {
		t.Fatal(err)
	}
	signed, err := os.ReadFile(archive)
	if err != nil {
		t.Fatal(err)
	}
	pkg, err := s1upgrade.OpenMiniS1(bytes.NewReader(signed), key)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		id   string
		body []byte
		code int
	}{
		{"different signed package", strings.Repeat("0", 64), signed, http.StatusBadRequest},
		{"truncated stream", pkg.Manifest.ID, signed[:len(signed)-1], http.StatusBadRequest},
		{"confirmed signed package", pkg.Manifest.ID, signed, http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			called := false
			finished := make(chan struct{})
			handler := miniS1RecoveryPage(tc.id, key, func(mini bool, path string) error {
				called = true
				stored, err := os.ReadFile(path)
				if err != nil || !mini || !bytes.Equal(stored, signed) {
					t.Fatalf("incorrect staged firmware: %v", err)
				}
				return nil
			}, nil, finished)
			request := httptest.NewRequest(http.MethodPost, "http://"+miniS1RecoveryAddress+"/upgrade", bytes.NewReader(tc.body))
			request.Header.Set("Content-Type", "application/octet-stream")
			request.Header.Set("X-CMCC-Recovery", "1")
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != tc.code || called != (tc.code == http.StatusOK) {
				t.Fatalf("status %d, called %v, body %s", response.Code, called, response.Body)
			}
		})
	}
}
