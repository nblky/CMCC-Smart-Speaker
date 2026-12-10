// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"

	"cmcc-sl1/webui/internal/s1upgrade"
)

func s1InstallState() map[string]any {
	key, _ := os.ReadFile(s1upgrade.PublicKey)
	persistent := s1UpgradeDataAvailable()
	ready := persistent && len(key) == 32 &&
		s1upgrade.KernelOption("root=ubi0:rootfs") && s1upgrade.CheckRecovery(key) == nil
	return map[string]any{
		"signedUpload":     persistent && len(key) == 32,
		"installReady":     ready,
		"installedVersion": s1upgrade.Read(filepath.Join(s1upgrade.StagedPath, "installed")),
	}
}

func s1UpgradeDataAvailable() bool {
	var stat syscall.Statfs_t
	return configDir != runtimeDir && syscall.Statfs(filepath.Dir(s1upgrade.StagedPath), &stat) == nil &&
		stat.Type == 0x24051905 // UBIFS_SUPER_MAGIC
}

func s1StageSignedUpgrade(w http.ResponseWriter, r *http.Request) {
	if model != s1upgrade.Model {
		fail(w, 404, "firmware upgrade unavailable")
		return
	}
	if r.Header.Get("Content-Type") != "application/octet-stream" {
		fail(w, 415, "binary firmware package required")
		return
	}
	if !s1FirmwareCheckMu.TryLock() {
		fail(w, 409, "a firmware operation is already running")
		return
	}
	defer s1FirmwareCheckMu.Unlock()
	key, err := os.ReadFile(s1upgrade.PublicKey)
	if err != nil || len(key) != 32 || !s1UpgradeDataAvailable() {
		fail(w, 409, "signed upload requires the CMCC-S1 key and persistent data volume")
		return
	}
	if r.ContentLength <= 0 || r.ContentLength > s1upgrade.UploadLimit {
		fail(w, 413, "invalid firmware upload size")
		return
	}
	m, err := s1SaveSignedUpgrade(w, r, key)
	if err != nil {
		fail(w, 400, err.Error())
		return
	}
	reply(w, 200, map[string]any{
		"package": m, "id": m.ID,
		"installReady": s1upgrade.KernelOption("root=ubi0:rootfs") && s1upgrade.CheckRecovery(key) == nil,
	})
}

func s1SaveSignedUpgrade(w http.ResponseWriter, r *http.Request, key []byte) (s1upgrade.Manifest, error) {
	var m s1upgrade.Manifest
	dir := s1upgrade.StagedPath
	if err := os.Mkdir(dir, 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return m, err
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() {
		return m, errors.New("invalid firmware staging directory")
	}
	if _, err := os.Stat(filepath.Join(dir, "pending")); !errors.Is(err, os.ErrNotExist) {
		return m, errors.New("a confirmed firmware upgrade is pending")
	}
	// There is only room for one release in data.
	dest := filepath.Join(dir, "package.tar.gz")
	if err := os.Remove(dest); err != nil && !errors.Is(err, os.ErrNotExist) {
		return m, err
	}
	// The exclusive handler owns this name, including after an interrupted upload.
	partial := filepath.Join(dir, "upload.tmp")
	if err := os.Remove(partial); err != nil && !errors.Is(err, os.ErrNotExist) {
		return m, err
	}
	var stat syscall.Statfs_t
	const reserve = 4 << 20
	if err := syscall.Statfs(dir, &stat); err != nil ||
		uint64(stat.Bavail)*uint64(stat.Bsize) < uint64(r.ContentLength+reserve) {
		return m, errors.New("not enough free space on data for this package")
	}
	file, err := os.OpenFile(partial, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		return m, err
	}
	defer file.Close()
	defer os.Remove(partial)
	body := http.MaxBytesReader(w, r.Body, s1upgrade.UploadLimit)
	defer body.Close()
	m, err = s1upgrade.Verify(io.TeeReader(body, file), key)
	if err != nil {
		return m, err
	}
	if err := file.Sync(); err != nil {
		return m, err
	}
	if err := file.Close(); err != nil {
		return m, err
	}
	if err := os.Rename(partial, dest); err != nil {
		return m, err
	}
	return m, s1upgrade.SyncDirectory(dir)
}

func s1ConfirmUpgrade(w http.ResponseWriter, r *http.Request) {
	if model != s1upgrade.Model || !s1upgrade.KernelOption("root=ubi0:rootfs") || !s1UpgradeDataAvailable() {
		fail(w, 409, "installation requires S1 NAND boot and persistent data")
		return
	}
	if !s1FirmwareCheckMu.TryLock() {
		fail(w, 409, "a firmware operation is already running")
		return
	}
	defer s1FirmwareCheckMu.Unlock()
	var request struct {
		ID string `json:"id"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&request) != nil || len(request.ID) != 64 {
		fail(w, 400, "invalid firmware confirmation")
		return
	}
	if err := s1ArmUpgrade(request.ID); err != nil {
		log.Printf("S1 firmware confirmation: %v", err)
		fail(w, 409, err.Error())
		return
	}
	reply(w, 202, true)
	queueS1Reboot()
}

func queueS1Reboot() {
	time.AfterFunc(500*time.Millisecond, func() {
		if err := exec.Command("/sbin/reboot").Run(); err != nil {
			log.Printf("S1 restart: %v", err)
		}
	})
}

func requestSpeakerFactoryReset() error {
	if configDir != "/run/sl1-config" {
		return errors.New("persistent settings unavailable")
	}
	dir, marker := "/run/cmcc-s1-data", "factory-reset"
	if model == "CMCC-SL1" {
		dir, marker = "/mnt/sl1-userdata", ".cmcc-sl1-factory-reset"
	}
	if err := saveSettingAt(dir, marker, []byte("pending\n")); err != nil {
		return err
	}
	queueS1Reboot()
	return nil
}

func s1ArmUpgrade(id string) error {
	key, err := os.ReadFile(s1upgrade.PublicKey)
	if err != nil || len(key) != 32 {
		return errors.New("upgrade public key unavailable")
	}
	if err := s1upgrade.CheckRecovery(key); err != nil {
		return err
	}
	f, err := os.Open(filepath.Join(s1upgrade.StagedPath, "package.tar.gz"))
	if err != nil {
		return errors.New("upload the signed package again")
	}
	defer f.Close()
	m, err := s1upgrade.Verify(f, key)
	if err != nil {
		return err
	}
	if m.ID != id {
		return errors.New("uploaded firmware changed before confirmation")
	}
	pending := filepath.Join(s1upgrade.StagedPath, "pending")
	if old := s1upgrade.Read(pending); old != "" && old != id {
		return errors.New("another firmware upgrade is pending")
	}
	if err := s1upgrade.WriteState(pending, id+"\n"); err != nil {
		return err
	}
	if err := s1upgrade.SetRecoveryRequest(true); err != nil {
		// Keep the staged state if the boot flag could have reached NAND.
		if armed, readErr := s1upgrade.RecoveryRequested(); readErr == nil && !armed {
			if clearErr := os.Remove(pending); clearErr != nil {
				log.Printf("S1 pending firmware state: %v", clearErr)
			} else if syncErr := s1upgrade.SyncDirectory(filepath.Dir(pending)); syncErr != nil {
				log.Printf("S1 pending firmware state: %v", syncErr)
			}
		}
		return err
	}
	return nil
}
