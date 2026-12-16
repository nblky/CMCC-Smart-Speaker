// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"encoding/json"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"syscall"

	"cmcc-speaker/webui/internal/fwupgrade"
)

const s1MigrateTool = "/usr/sbin/cmcc-s1-migrate"
const s1MigrationLock = "/run/cmcc-s1-migration.lock"

var migrationVerified atomic.Bool

func migrationMode() bool {
	return model == fwupgrade.Model && (exists(s1MigrateTool) || strings.Contains(read("/proc/cmdline"), " cmcc_s1_migrate="))
}

func migrationBusy() bool {
	if !migrationMode() {
		return false
	}
	f, err := os.Open(s1MigrationLock)
	if err != nil {
		return !os.IsNotExist(err)
	}
	defer f.Close()
	return syscall.Flock(int(f.Fd()), syscall.LOCK_SH|syscall.LOCK_NB) != nil
}

// Only cache success after a full v3 readback on a read-only partition.
// The worker also takes a process lock shared with direct SSH invocations.
func migrationState() (string, string) {
	if !migrationMode() {
		return "", ""
	}
	if migrationVerified.Load() {
		return "ready", ""
	}
	if !s1UpgradeDataAvailable() {
		return "blocked", "Persistent data unavailable"
	}
	if migrationBusy() {
		return "busy", ""
	}
	output, err := exec.Command(s1MigrateTool, "status").CombinedOutput()
	result := strings.TrimSpace(string(output))
	if err == nil {
		switch result {
		case "ready":
			migrationVerified.Store(true)
			return result, ""
		case "pending":
			return result, ""
		}
	}
	return "blocked", result
}

func migrationComplete() bool {
	state, _ := migrationState()
	return state == "" || state == "ready"
}

func s1MigrateRecovery(w http.ResponseWriter, r *http.Request) {
	if !migrationMode() {
		fail(w, 404, "Recovery migration unavailable")
		return
	}
	if !reportAccess(r) {
		fail(w, 403, "sign in with a Web password or connect via USB")
		return
	}
	const message = fwupgrade.RecoveryLabel
	var body struct {
		Confirm string `json:"confirm"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256))
	dec.DisallowUnknownFields()
	if dec.Decode(&body) != nil || dec.Decode(new(any)) != io.EOF || body.Confirm != message {
		fail(w, 400, "explicit Recovery confirmation required")
		return
	}
	if !cmccFirmwareCheckMu.TryLock() {
		fail(w, 409, "firmware operation busy")
		return
	}
	defer cmccFirmwareCheckMu.Unlock()
	if state, _ := migrationState(); state != "pending" {
		fail(w, 409, "Recovery migration not pending")
		return
	}
	// A dropped browser connection must not abort NAND programming. No client
	// filename, device node or image is ever accepted by this endpoint.
	output, err := exec.Command(s1MigrateTool, "install", "--confirm").Output()
	text := strings.TrimSpace(string(output))
	if err != nil || text != "reboot" {
		if failure, ok := err.(*exec.ExitError); ok {
			text = strings.TrimSpace(string(failure.Stderr))
		}
		if text == "" {
			text = "migration failed, check the device log"
		}
		log.Printf("Recovery migration: %v %s", err, text)
		fail(w, 409, "Recovery: "+text)
		return
	}
	reply(w, 202, true)
	queueCMCCReboot()
}
