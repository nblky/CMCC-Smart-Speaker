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

	"cmcc-speaker/webui/internal/fwupgrade"
)

func TestMiniS1RecoveryInstallsOnlyConfirmedPackage(t *testing.T) {
	dir := t.TempDir()
	system := make([]byte, 0x1f000)
	binary.LittleEndian.PutUint32(system, 0x06101831)
	system[20] = 6
	binary.LittleEndian.PutUint32(system[32:], 2048)
	binary.LittleEndian.PutUint32(system[36:], 0x1f000)
	binary.LittleEndian.PutUint32(system[40:], 1)
	binary.LittleEndian.PutUint32(system[44:], 581)
	boot := make([]byte, 65)
	binary.BigEndian.PutUint32(boot, 0x27051956)
	binary.BigEndian.PutUint32(boot[12:], 1)
	binary.BigEndian.PutUint32(boot[16:], 0x81f00000)
	binary.BigEndian.PutUint32(boot[20:], 0x81f00000)
	binary.BigEndian.PutUint32(boot[24:], crc32.ChecksumIEEE(boot[64:]))
	copy(boot[28:], []byte{5, 5, 2, 0})
	copy(boot[32:], "MINI-S1I 7.3.8 NAND")
	binary.BigEndian.PutUint32(boot[4:], crc32.ChecksumIEEE(boot[:64]))
	systemFile, bootFile := filepath.Join(dir, "system"), filepath.Join(dir, "kernel")
	for filename, data := range map[string][]byte{systemFile: system, bootFile: boot} {
		if err := os.WriteFile(filename, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	archive := filepath.Join(dir, "upgrade.tar.gz")
	if err := pack([]string{"test", "7.3.8", systemFile, bootFile, archive}, "pack-mini-s1"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(archive)
	if err != nil {
		t.Fatal(err)
	}
	pkg, err := fwupgrade.OpenMiniS1(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		id   string
		body []byte
		code int
	}{
		{"different package", strings.Repeat("0", 64), data, http.StatusBadRequest},
		{"truncated stream", pkg.Manifest.ID, data[:len(data)-1], http.StatusBadRequest},
		{"confirmed package", pkg.Manifest.ID, data, http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			called := false
			finished := make(chan struct{})
			handler := miniS1RecoveryPage(tc.id, func(mini bool, path string) error {
				called = true
				stored, err := os.ReadFile(path)
				if err != nil || !mini || !bytes.Equal(stored, data) {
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
