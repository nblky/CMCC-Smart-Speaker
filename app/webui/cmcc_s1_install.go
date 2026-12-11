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
	return upgradeDataAvailable(s1upgrade.StagedPath)
}

func upgradeDataAvailable(staged string) bool {
	var stat syscall.Statfs_t
	return configDir != runtimeDir && syscall.Statfs(filepath.Dir(staged), &stat) == nil &&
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
	m, err := saveSignedUpgrade(w, r, key, s1upgrade.StagedPath, s1upgrade.UploadLimit, s1upgrade.Open)
	if err != nil {
		fail(w, 400, err.Error())
		return
	}
	reply(w, 200, map[string]any{
		"package": m, "id": m.ID,
		"installReady": s1upgrade.KernelOption("root=ubi0:rootfs") && s1upgrade.CheckRecovery(key) == nil,
	})
}

func saveSignedUpgrade(w http.ResponseWriter, r *http.Request, key []byte, dir string, limit int64,
	open func(io.Reader, []byte) (*s1upgrade.Package, error)) (s1upgrade.Manifest, error) {
	var m s1upgrade.Manifest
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
	if !upgradeSpaceAvailable(dir, r.ContentLength) {
		return m, errors.New("not enough free space on data for this package")
	}
	file, err := os.OpenFile(partial, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		return m, err
	}
	defer file.Close()
	defer os.Remove(partial)
	body := http.MaxBytesReader(w, r.Body, limit)
	defer body.Close()
	archive, err := open(io.TeeReader(body, file), key)
	if err != nil {
		return m, err
	}
	if err := archive.Walk(nil, nil); err != nil {
		return m, err
	}
	m = archive.Manifest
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

func upgradeSpaceAvailable(dir string, size int64) bool {
	var stat syscall.Statfs_t
	const reserve = 4 << 20
	return syscall.Statfs(dir, &stat) == nil &&
		uint64(stat.Bavail)*uint64(stat.Bsize) >= uint64(size+reserve)
}

func s1ConfirmUpgrade(w http.ResponseWriter, r *http.Request) {
	if model == s1upgrade.MiniS1Model {
		key, _ := os.ReadFile(s1upgrade.MiniS1PublicKey)
		if !miniS1InstallReady(key) {
			fail(w, 409, "installation requires writable MINI-S1 NAND and matching recovery")
			return
		}
		confirmStagedUpgrade(w, r, func(id string) error {
			if id == miniS1RAMVerifiedID {
				if err := armVerifiedUpgrade(id, s1upgrade.MiniS1StagedPath, s1upgrade.MiniS1RecoveryRequested,
					s1upgrade.SetMiniS1RecoveryRequest); err != nil {
					return err
				}
				miniS1RAMVerifiedID = ""
				return nil
			}
			return armStagedUpgrade(id, s1upgrade.MiniS1StagedPath, key, s1upgrade.OpenMiniS1,
				s1upgrade.MiniS1RecoveryRequested, s1upgrade.SetMiniS1RecoveryRequest)
		})
		return
	}
	if model != s1upgrade.Model || !s1upgrade.KernelOption("root=ubi0:rootfs") || !s1UpgradeDataAvailable() {
		fail(w, 409, "installation requires S1 NAND boot and persistent data")
		return
	}
	confirmStagedUpgrade(w, r, s1ArmUpgrade)
}

func confirmStagedUpgrade(w http.ResponseWriter, r *http.Request, arm func(string) error) {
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
	if err := arm(request.ID); err != nil {
		log.Printf("%s firmware confirmation: %v", model, err)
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
	switch model {
	case "CMCC-SL1":
		dir, marker = "/mnt/sl1-userdata", ".cmcc-sl1-factory-reset"
	case "MINI-S1":
		dir, marker = filepath.Join(s1upgrade.MiniS1Data, "cmcc-mini-s1"), "factory-reset"
	}
	if err := saveSettingAt(dir, marker, []byte("pending\n")); err != nil {
		return err
	}
	if model == "MINI-S1" {
		flashMiniFactoryReset()
		err := exec.Command("/sbin/reboot").Run()
		if err != nil {
			s1Ring.Lock()
			s1Ring.resetFlashing = false
			s1Ring.Unlock()
		}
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
	return armStagedUpgrade(id, s1upgrade.StagedPath, key, s1upgrade.Open, s1upgrade.RecoveryRequested, s1upgrade.SetRecoveryRequest)
}

func armStagedUpgrade(id, dir string, key []byte, open func(io.Reader, []byte) (*s1upgrade.Package, error),
	requested func() (bool, error), setRequest func(bool) error) error {
	f, err := os.Open(filepath.Join(dir, "package.tar.gz"))
	if err != nil {
		return errors.New("upload the signed package again")
	}
	defer f.Close()
	archive, err := open(f, key)
	if err != nil {
		return err
	}
	if archive.Manifest.ID != id {
		return errors.New("uploaded firmware changed before confirmation")
	}
	if err := archive.Walk(nil, nil); err != nil {
		return err
	}
	return armVerifiedUpgrade(id, dir, requested, setRequest)
}

func armVerifiedUpgrade(id, dir string, requested func() (bool, error), setRequest func(bool) error) error {
	if err := os.Mkdir(dir, 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	if info, err := os.Lstat(dir); err != nil || !info.IsDir() {
		return errors.New("invalid firmware staging directory")
	}
	pending := filepath.Join(dir, "pending")
	if old := s1upgrade.Read(pending); old != "" && old != id {
		return errors.New("another firmware upgrade is pending")
	}
	if err := s1upgrade.WriteState(pending, id+"\n"); err != nil {
		return err
	}
	if err := setRequest(true); err != nil {
		// Keep the staged state if the boot flag could have reached NAND.
		if armed, readErr := requested(); readErr == nil && !armed {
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
