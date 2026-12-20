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

	"cmcc-speaker/webui/internal/fwupgrade"
)

func s1InstallState() map[string]any {
	free, persistent := upgradeDataSpace(fwupgrade.StagedPath)
	nand := persistent && fwupgrade.KernelOption("root=ubi0:rootfs")
	state, reason := migrationState()
	ready := nand && (state == "" || state == "ready") && fwupgrade.CheckRecovery() == nil
	result := map[string]any{
		"recoveryRequired": nand && !ready,
		"installReady":     ready,
		"installedVersion": firmwareVersion(),
	}
	if nand {
		// Snapshot only. Stage still checks available space after cleaning up
		// a previous unconfirmed upload and before accepting new data.
		result["stageFreeBytes"] = free
	}
	if state != "" {
		result["recoveryMigration"] = state
		result["reason"] = reason
	}
	return result
}

func s1UpgradeDataAvailable() bool {
	return upgradeDataAvailable(fwupgrade.StagedPath)
}

func upgradeDataAvailable(staged string) bool {
	_, ok := upgradeDataSpace(staged)
	return ok
}

func upgradeDataSpace(staged string) (uint64, bool) {
	var stat syscall.Statfs_t
	if configDir == runtimeDir || syscall.Statfs(filepath.Dir(staged), &stat) != nil || stat.Type != 0x24051905 {
		return 0, false // Require UBIFS, never report RAM as firmware staging space.
	}
	return uint64(stat.Bavail) * uint64(stat.Bsize), true
}

func s1StageUpgrade(w http.ResponseWriter, r *http.Request) {
	if model != fwupgrade.Model {
		fail(w, 404, "firmware upgrade unavailable")
		return
	}
	if r.Header.Get("Content-Type") != "application/octet-stream" {
		fail(w, 415, "binary firmware package required")
		return
	}
	if !cmccFirmwareCheckMu.TryLock() {
		fail(w, 409, "a firmware operation is already running")
		return
	}
	defer cmccFirmwareCheckMu.Unlock()
	unlock, err := lockServiceUpdate()
	if err != nil {
		fail(w, 409, err.Error())
		return
	}
	defer unlock()
	if !s1UpgradeDataAvailable() || !fwupgrade.KernelOption("root=ubi0:rootfs") || !migrationComplete() || fwupgrade.CheckRecovery() != nil {
		fail(w, 409, "installation requires persistent data and matching CMCC-S1 recovery")
		return
	}
	if r.ContentLength <= 0 || r.ContentLength > fwupgrade.UploadLimit {
		fail(w, 413, "invalid firmware upload size")
		return
	}
	m, err := saveUpgrade(w, r, fwupgrade.StagedPath, fwupgrade.UploadLimit, fwupgrade.Open)
	if err != nil {
		fail(w, 400, err.Error())
		return
	}
	reply(w, 200, map[string]any{
		"package": m, "id": m.ID,
		"installReady": true,
	})
}

func saveUpgrade(w http.ResponseWriter, r *http.Request, dir string, limit int64,
	open func(io.Reader) (*fwupgrade.Package, error)) (fwupgrade.Manifest, error) {
	var m fwupgrade.Manifest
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
	archive, err := open(io.TeeReader(body, file))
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
	return m, fwupgrade.SyncDirectory(dir)
}

func upgradeSpaceAvailable(dir string, size int64) bool {
	var stat syscall.Statfs_t
	const reserve = 4 << 20
	return syscall.Statfs(dir, &stat) == nil &&
		uint64(stat.Bavail)*uint64(stat.Bsize) >= uint64(size+reserve)
}

func cmccConfirmUpgrade(w http.ResponseWriter, r *http.Request) {
	if model == miniModel {
		if !miniS1InstallReady() {
			fail(w, 409, "installation requires writable MINI S1I NAND and matching recovery")
			return
		}
		confirmStagedUpgrade(w, r, func(id string) error {
			if id == miniS1RAMVerifiedID {
				if err := armVerifiedUpgrade(id, fwupgrade.MiniS1StagedPath, fwupgrade.MiniS1RecoveryRequested,
					fwupgrade.SetMiniS1RecoveryRequest); err != nil {
					return err
				}
				miniS1RAMVerifiedID = ""
				return nil
			}
			return armStagedUpgrade(id, fwupgrade.MiniS1StagedPath, fwupgrade.OpenMiniS1,
				fwupgrade.MiniS1RecoveryRequested, fwupgrade.SetMiniS1RecoveryRequest)
		})
		return
	}
	if model != fwupgrade.Model || !fwupgrade.KernelOption("root=ubi0:rootfs") || !s1UpgradeDataAvailable() {
		fail(w, 409, "installation requires S1 NAND boot and persistent data")
		return
	}
	confirmStagedUpgrade(w, r, s1ArmUpgrade)
}

func confirmStagedUpgrade(w http.ResponseWriter, r *http.Request, arm func(string) error) {
	if !cmccFirmwareCheckMu.TryLock() {
		fail(w, 409, "a firmware operation is already running")
		return
	}
	defer cmccFirmwareCheckMu.Unlock()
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
	queueCMCCReboot()
}

func queueCMCCReboot() {
	time.AfterFunc(500*time.Millisecond, func() {
		// A direct SSH update could have started during the response delay.
		// Hold the same lock until shutdown starts and bar any new writer.
		if migrationMode() {
			f, err := os.OpenFile(s1MigrationLock, os.O_RDWR|os.O_CREATE, 0600)
			if err != nil {
				log.Printf("Recovery reboot lock: %v", err)
				return
			}
			defer f.Close()
			if syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
				log.Print("Recovery operation busy, reboot cancelled")
				return
			}
			if err := os.WriteFile("/run/cmcc-s1-rebooting", []byte("1"), 0600); err != nil {
				log.Print(err)
				return
			}
		}
		if err := exec.Command("/sbin/reboot").Run(); err != nil {
			if migrationMode() {
				_ = os.Remove("/run/cmcc-s1-rebooting")
			}
			log.Printf("CMCC restart: %v", err)
		}
	})
}

func requestSpeakerFactoryReset() error {
	if model == fwupgrade.Model {
		return errors.New("S1 cannot verify simultaneous play and mute keys")
	}
	if migrationBusy() {
		return errors.New("Recovery operation busy")
	}
	if configDir != "/run/cmcc-config" {
		return errors.New("persistent settings unavailable")
	}
	var dir string
	switch model {
	case "CMCC-SL1":
		dir = "/mnt/sl1-userdata"
	case miniModel:
		dir = fwupgrade.MiniS1Data
	default:
		return errors.New("unknown speaker model")
	}
	if err := saveSettingAt(dir, ".cmcc-settings-v2-reset", []byte("pending\n")); err != nil {
		return err
	}
	if model == miniModel {
		flashMiniFactoryReset()
		err := exec.Command("/sbin/reboot").Run()
		if err != nil {
			cmccRing.Lock()
			cmccRing.resetFlashing = false
			cmccRing.Unlock()
		}
		return err
	}
	queueCMCCReboot()
	return nil
}

func s1ArmUpgrade(id string) error {
	unlock, err := lockServiceUpdate()
	if err != nil {
		return err
	}
	defer unlock()
	if !migrationComplete() {
		return errors.New("finish Recovery migration and reboot first")
	}
	if err := fwupgrade.CheckRecovery(); err != nil {
		return err
	}
	return armStagedUpgrade(id, fwupgrade.StagedPath, fwupgrade.Open, fwupgrade.RecoveryRequested, fwupgrade.SetRecoveryRequest)
}

func armStagedUpgrade(id, dir string, open func(io.Reader) (*fwupgrade.Package, error),
	requested func() (bool, error), setRequest func(bool) error) error {
	f, err := os.Open(filepath.Join(dir, "package.tar.gz"))
	if err != nil {
		return errors.New("upload the package again")
	}
	defer f.Close()
	archive, err := open(f)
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
	if old := fwupgrade.Read(pending); old != "" && old != id {
		return errors.New("another firmware upgrade is pending")
	}
	if err := fwupgrade.WriteState(pending, id+"\n"); err != nil {
		return err
	}
	if err := setRequest(true); err != nil {
		// Keep the staged state if the boot flag could have reached NAND.
		if armed, readErr := requested(); readErr == nil && !armed {
			if clearErr := os.Remove(pending); clearErr != nil {
				log.Printf("CMCC pending firmware state: %v", clearErr)
			} else if syncErr := fwupgrade.SyncDirectory(filepath.Dir(pending)); syncErr != nil {
				log.Printf("CMCC pending firmware state: %v", syncErr)
			}
		}
		return err
	}
	return nil
}
