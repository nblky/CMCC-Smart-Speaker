// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestMiniS1ResumeBackup(t *testing.T) {
	data := []byte("0123456789")
	sum := sha256.Sum256(data)
	for _, tc := range []struct {
		offset, sourceLength int64
		wantErr              error
	}{
		{0, 10, nil},
		{5, 10, nil},
		{5, 8, io.ErrUnexpectedEOF},
	} {
		response := httptest.NewRecorder()
		checksum, err := streamMiniBackup(response, int64(len(data)), tc.offset, func(out io.Writer) error {
			if _, err := out.Write(data[:3]); err != nil {
				return err
			}
			_, err := out.Write(data[3:tc.sourceLength])
			return err
		})
		if !errors.Is(err, tc.wantErr) {
			t.Fatalf("offset %d length %d: got error %v, want %v", tc.offset, tc.sourceLength, err, tc.wantErr)
		}
		if tc.wantErr != nil {
			if checksum != "" {
				t.Fatal("truncated backup returned a checksum")
			}
			continue
		}
		if checksum != hex.EncodeToString(sum[:]) || !bytes.Equal(response.Body.Bytes(), data[tc.offset:]) {
			t.Fatalf("offset %d: incorrect checksum or backup contents", tc.offset)
		}
	}
}

func TestMiniS1SupportedFactoryBootloaders(t *testing.T) {
	for _, hash := range []string{miniStockLoaderMarch2019, miniStockLoaderMay2019} {
		if !supportedMiniInstallerBootloader(installerPartition{usable: miniStockLoaderSize}, hash) {
			t.Fatalf("rejected known U-Boot %s", hash)
		}
		if supportedMiniInstallerBootloader(installerPartition{usable: miniStockLoaderSize - 131072}, hash) {
			t.Fatalf("accepted U-Boot %s with a bad eraseblock", hash)
		}
	}
}

func TestMiniS1UnknownBootloaderDiagnostic(t *testing.T) {
	data := bytes.Repeat([]byte{0xff}, miniStockLoaderSize)
	sum := sha256.Sum256(data)
	digest := hex.EncodeToString(sum[:])
	parts := map[string]installerPartition{"uboot": {usable: miniStockLoaderSize - 131072}}
	preflight := miniInstallerBootSelection(installerPartition{usable: miniStockLoaderSize}, digest)
	if preflight == nil || preflight.Error() != "unrecognized CMCC-MINI S1I factory bootloader" {
		t.Fatal("unrecognized U-Boot passed preflight")
	}
	handler := miniS1InstallerHandler(parts, preflight, data)
	call := func(method, path, peer string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, "http://192.168.78.1"+path, nil)
		req.RemoteAddr = peer
		req.Header.Set("X-CMCC-Installer", "1")
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, req)
		return response
	}
	const usbPeer = "192.168.78.2:4321"
	response := call(http.MethodGet, "/installer", usbPeer)
	var status struct {
		PreflightError string
		UbootSHA256    string
		UbootBadBlocks int
		Backups        map[string]string
	}
	if err := json.Unmarshal(response.Body.Bytes(), &status); err != nil {
		t.Fatal(err)
	}
	if response.Code != http.StatusOK || status.PreflightError != preflight.Error() ||
		status.UbootSHA256 != digest || status.UbootBadBlocks != 1 || len(status.Backups) != 0 {
		t.Fatalf("unexpected installer status %d: %s", response.Code, response.Body)
	}
	response = call(http.MethodGet, "/diagnostic/uboot", usbPeer)
	if response.Code != http.StatusOK || !bytes.Equal(response.Body.Bytes(), data) {
		t.Fatalf("unexpected diagnostic response %d with %d bytes", response.Code, response.Body.Len())
	}
	for _, target := range []struct{ method, path string }{
		{http.MethodGet, "/backup/uboot"},
		{http.MethodPost, "/install"},
		{http.MethodPost, "/recovery-only"},
	} {
		if got := call(target.method, target.path, usbPeer).Code; got != http.StatusServiceUnavailable {
			t.Errorf("%s %s returned %d, want 503", target.method, target.path, got)
		}
	}
	if got := call(http.MethodGet, "/diagnostic/uboot", "192.168.78.3:4321").Code; got != http.StatusForbidden {
		t.Errorf("diagnostic requested by another network peer returned %d, want 403", got)
	}
}
