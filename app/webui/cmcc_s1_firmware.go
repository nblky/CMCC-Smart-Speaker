// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"archive/tar"
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"sync"
)

const s1EraseBlockSize = 0x20000

var s1FirmwareCheckMu sync.Mutex

type s1UpgradeManifest struct {
	Format       string `json:"format"`
	Model        string `json:"model"`
	Version      string `json:"version"`
	Kernel       string `json:"kernel"`
	SystemBytes  int64  `json:"systemBytes"`
	SystemSHA256 string `json:"systemSha256"`
}

func s1FirmwareStatus() map[string]any {
	cmdline := strings.Fields(read("/proc/cmdline"))
	mode := "unknown"
	switch {
	case slices.Contains(cmdline, "rdinit=/init"):
		mode = "ram"
	case slices.Contains(cmdline, "root=ubi0:rootfs"):
		mode = "nand"
	}
	return map[string]any{
		"kernel":             read("/proc/sys/kernel/osrelease"),
		"bootMode":           mode,
		"partitions":         s1FirmwarePartitions(),
		"settingsPersistent": configDir != runtimeDir,
		"upgrade":            s1InstallState(),
	}
}

func s1FirmwarePartitions() map[string]int64 {
	partitions := map[string]int64{}
	devices, _ := filepath.Glob("/sys/class/mtd/mtd[0-9]*")
	for _, device := range devices {
		name := read(filepath.Join(device, "name"))
		switch name {
		case "boot", "system", "data":
			if size, ok := readNumber(filepath.Join(device, "size")).(int64); ok {
				partitions[name] = size
			}
		}
	}
	return partitions
}

func checkS1FirmwareUpload(w http.ResponseWriter, r *http.Request) {
	if model != "CMCC-S1" {
		fail(w, 404, "firmware check unavailable")
		return
	}
	if r.Header.Get("Content-Type") != "application/octet-stream" {
		fail(w, 415, "binary firmware package required")
		return
	}
	systemSize := s1FirmwarePartitions()["system"]
	if systemSize <= 0 {
		fail(w, 409, "system partition unavailable")
		return
	}
	limit := systemSize + 64*1024
	if r.ContentLength > limit {
		fail(w, 413, "firmware package too large")
		return
	}
	if !s1FirmwareCheckMu.TryLock() {
		fail(w, 409, "a firmware check is already running")
		return
	}
	defer s1FirmwareCheckMu.Unlock()
	body := http.MaxBytesReader(w, r.Body, limit)
	defer body.Close()
	manifest, err := checkS1Upgrade(body, systemSize, read("/proc/sys/kernel/osrelease"))
	if err != nil {
		fail(w, 400, err.Error())
		return
	}
	reply(w, 200, manifest)
}

func checkS1Upgrade(body io.Reader, systemSize int64, kernel string) (s1UpgradeManifest, error) {
	var manifest s1UpgradeManifest
	archive := tar.NewReader(body)
	header, err := archive.Next()
	if err != nil || header.Name != "manifest.json" || header.Typeflag != tar.TypeReg || header.Size <= 0 || header.Size > 4096 {
		return manifest, errors.New("select a CMCC-S1 sysupgrade TAR package")
	}
	raw, err := io.ReadAll(archive)
	if err != nil || json.Unmarshal(raw, &manifest) != nil {
		return manifest, errors.New("invalid firmware manifest")
	}
	if manifest.Format != "cmcc-s1-sysupgrade-v1" || manifest.Model != "CMCC-S1" {
		return manifest, errors.New("firmware package is for a different device or format")
	}
	if strings.TrimSpace(manifest.Version) == "" || len(manifest.Version) > 64 {
		return manifest, errors.New("invalid firmware version")
	}
	if kernel == "" || manifest.Kernel != kernel {
		return manifest, errors.New("firmware package requires a different kernel")
	}
	header, err = archive.Next()
	if err != nil || header.Name != "system.ubi" || header.Typeflag != tar.TypeReg ||
		header.Size != manifest.SystemBytes || header.Size < s1EraseBlockSize ||
		header.Size > systemSize || header.Size%s1EraseBlockSize != 0 {
		return manifest, errors.New("invalid system image size or layout")
	}
	hash := sha256.New()
	payload := io.TeeReader(archive, hash)
	var ubi [64]byte
	if _, err := io.ReadFull(payload, ubi[:]); err != nil || string(ubi[:4]) != "UBI#" || ubi[4] != 1 ||
		binary.BigEndian.Uint32(ubi[16:20]) != 2048 || binary.BigEndian.Uint32(ubi[20:24]) != 4096 {
		return manifest, errors.New("invalid CMCC-S1 UBI header")
	}
	if n, err := io.Copy(io.Discard, payload); err != nil || n+int64(len(ubi)) != manifest.SystemBytes {
		return manifest, errors.New("system image upload incomplete")
	}
	if !strings.EqualFold(hex.EncodeToString(hash.Sum(nil)), manifest.SystemSHA256) {
		return manifest, errors.New("system image SHA-256 mismatch")
	}
	if _, err := archive.Next(); err != io.EOF {
		return manifest, errors.New("unexpected file in firmware archive")
	}
	trailer, err := io.ReadAll(io.LimitReader(body, 10241))
	if err != nil || len(trailer) > 10240 || len(bytes.Trim(trailer, "\x00")) > 0 {
		return manifest, errors.New("unexpected data after firmware archive")
	}
	return manifest, nil
}
