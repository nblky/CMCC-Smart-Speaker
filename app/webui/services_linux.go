// SPDX-License-Identifier: GPL-2.0-only
//go:build linux && s1services

package main

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"cmcc-speaker/webui/internal/fwupgrade"
	"cmcc-speaker/webui/internal/service"
)

// A short-lived, local-only invocation of the gateway binary. Nothing here
// accepts a key, executable path or arbitrary command from an upload.
const (
	serviceRAM   = "/run/cmcc-service"
	serviceLink  = serviceRAM + "/active"
	serviceStore = "/run/cmcc-s1-data/services"
	serviceTrust = "/etc/cmcc-s1-service.pub"
	serviceInit  = "/etc/init.d/S48cmcc-sserverd"
)

func serviceUI() string {
	if exists(serviceLink + "/ui/index.html") {
		return serviceLink + "/ui/"
	}
	return remoteDir
}
func lockServiceUpdate() (func(), error) {
	f, err := os.OpenFile("/run/cmcc-s1-upgrade.lock", os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return nil, err
	}
	if err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, errors.New("another S1 update is running")
	}
	return func() { f.Close() }, nil
}
func privateRoot(path string) error {
	if err := os.Mkdir(path, 0700); err != nil && !os.IsExist(err) {
		return err
	}
	info, err := os.Lstat(path)
	if err != nil || !info.IsDir() || info.Mode().Perm() != 0700 || info.Sys().(*syscall.Stat_t).Uid != 0 {
		return errors.New("untrusted service directory")
	}
	return nil
}
func prepareSlots() error {
	var data syscall.Statfs_t
	const flags = syscall.MS_NODEV | syscall.MS_NOSUID | syscall.MS_NOEXEC
	if !exists(settingsReady) || syscall.Statfs(filepath.Dir(serviceStore), &data) != nil || data.Type != 0x24051905 || data.Flags&flags != flags {
		return errors.New("protected S1 UBIFS data volume required")
	}
	if err := privateRoot(serviceStore); err != nil {
		return err
	}
	if err := privateRoot(serviceRAM); err != nil {
		return err
	}
	var dir, parent syscall.Stat_t
	if syscall.Stat(serviceRAM, &dir) != nil || syscall.Stat("/run", &parent) != nil {
		return errors.New("cannot check service RAM")
	}
	if dir.Dev == parent.Dev {
		// Two complete slots at peak, with per-file rounding. No allocation
		// at boot when the OS has no trust key or no committed selections.
		if err := syscall.Mount("tmpfs", serviceRAM, "tmpfs", syscall.MS_NOSUID|syscall.MS_NODEV, "mode=0700,size=3m"); err != nil {
			return err
		}
	}
	var ram syscall.Statfs_t
	if syscall.Statfs(serviceRAM, &ram) != nil || ram.Type != 0x01021994 || ram.Flags&flags != syscall.MS_NODEV|syscall.MS_NOSUID || uint64(ram.Blocks)*uint64(ram.Bsize) > 3<<20 {
		return errors.New("invalid service tmpfs")
	}
	return nil
}

// Check the actual service process and both local RPC paths. Never play a
// sound, write a mixer control, or require an online HA server for a probe.
func serviceProbe(slot string) (cmccAudioState, error) {
	var state cmccAudioState
	bin := "/usr/bin/cmcc-sserverd"
	if slot != "" {
		bin = serviceRAM + "/" + slot + "/cmcc-sserverd"
	}
	pid, err := strconv.Atoi(read("/run/cmcc-sserverd/pid"))
	if err != nil || pid <= 1 {
		return state, errors.New("missing service PID")
	}
	expected, err := os.Stat(bin)
	actual, procErr := os.Stat(fmt.Sprintf("/proc/%d/exe", pid))
	if err != nil || procErr != nil || !os.SameFile(expected, actual) {
		return state, errors.New("service process mismatch")
	}
	client := speakerClient("/run/cmcc-sserverd/api.sock")
	client.Timeout = 800 * time.Millisecond
	get := func(endpoint string, out any) error {
		res, err := client.Get("http://localhost/api/v1/" + endpoint)
		if err != nil {
			return err
		}
		defer res.Body.Close()
		data, err := io.ReadAll(io.LimitReader(res.Body, 4097))
		if err != nil || len(data) > 4096 || res.StatusCode != 200 || json.Unmarshal(data, out) != nil {
			return errors.New("service probe failed")
		}
		return nil
	}
	var health struct {
		Service, Model, Version string
		API                     int `json:"api_version"`
	}
	if err := get("health", &health); err != nil || health.Service != "cmcc-sserverd" || health.Model != "CMCC-S1" || health.Version == "" || health.API != 1 {
		return state, errors.New("bad service health")
	}
	var caps struct {
		Features struct {
			KeyInput *bool `json:"key_input"`
		}
	}
	if err := get("device/capabilities", &caps); err != nil || caps.Features.KeyInput == nil {
		return state, errors.New("S1 key protocol missing")
	}
	if !*caps.Features.KeyInput {
		// A VM or a board with no registered ADC can still recover over USB.
		paths, _ := filepath.Glob("/sys/class/input/event*/device/name")
		for _, path := range paths {
			if read(path) == "keys" {
				return state, errors.New("S1 key device not claimed")
			}
		}
	}
	var audio struct {
		Level, Percent, Step *int
		MediaMuted, MicMuted *bool
		MicPending           bool
	}
	if err := get("audio", &audio); err != nil || audio.Level == nil || audio.Percent == nil || audio.Step == nil || audio.MediaMuted == nil || audio.MicMuted == nil || audio.MicPending {
		return state, errors.New("audio unavailable or microphone transition pending")
	}
	state = cmccAudioState{Level: *audio.Level, Percent: *audio.Percent, Step: *audio.Step, MediaMuted: *audio.MediaMuted, MicMuted: *audio.MicMuted}
	if state.Percent < 1 || state.Percent > 100 || state.Step != cmccVolumeStep(state.Percent) || state.Level != state.audiblePercent() || state.MicMuted != exists(s1MicGate) {
		return state, errors.New("inconsistent S1 audio state")
	}
	return state, nil
}
func serviceAction(action string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	if err := exec.CommandContext(ctx, serviceInit, action).Run(); err != nil {
		return fmt.Errorf("S1 Rust %s: %w", action, err)
	}
	return nil
}
func selectService(slot string, before cmccAudioState) error {
	if err := serviceAction("stop"); err != nil {
		return err
	}
	if slot == "" {
		if err := os.Remove(serviceLink); err != nil && !os.IsNotExist(err) {
			return err
		}
	} else {
		tmp := serviceLink + ".new"
		if err := os.Remove(tmp); err != nil && !os.IsNotExist(err) {
			return err
		}
		if err := os.Symlink(slot, tmp); err != nil {
			return err
		}
		if err := os.Rename(tmp, serviceLink); err != nil {
			return err
		}
	}
	if err := serviceAction("start"); err != nil {
		return err
	}
	for i := 0; i < 3; i++ {
		time.Sleep(150 * time.Millisecond)
		after, err := serviceProbe(slot)
		if err != nil {
			return err
		}
		if after != before {
			return errors.New("S1 audio state changed during service trial")
		}
	}
	return nil
}
func serviceCommand(args []string) error {
	restore := len(args) == 1 && args[0] == "restore"
	if !restore && (len(args) != 2 || args[0] != "install") {
		return errors.New("expected service restore or service install SHA256 < package")
	}
	if os.Geteuid() != 0 || !rustMixer || !fwupgrade.KernelOption("root=ubi0:rootfs") {
		return errors.New("S1 NAND system required")
	}
	pub, err := service.ReadRegular(serviceTrust, ed25519.PublicKeySize)
	if err != nil || len(pub) != ed25519.PublicKeySize {
		return errors.New("service updates disabled without an OS trust key")
	}
	unlock, err := lockServiceUpdate()
	if err != nil {
		return err
	}
	defer unlock()
	if _, err := os.Lstat(fwupgrade.StagedPath + "/pending"); !os.IsNotExist(err) {
		return errors.New("firmware update pending")
	}
	switch cmccVoicePhase() {
	case "idle", "offline":
	default:
		return errors.New("voice service busy")
	}
	if err := prepareSlots(); err != nil {
		return err
	}
	active, err := os.Readlink(serviceLink)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if (active != "" && active != "a" && active != "b" && active != "c") || (active != "" && restore) {
		return errors.New("unexpected running service slot")
	}
	gateway, err := service.GatewayDigest("/usr/bin/cmcc-web")
	if err != nil {
		return err
	}
	var before cmccAudioState
	for attempt := 0; attempt < 30; attempt++ {
		before, err = serviceProbe(active)
		if err == nil {
			break
		}
		if !restore || exists("/run/cmcc-media-volume.sock") {
			return err
		}
		time.Sleep(100 * time.Millisecond)
	}
	if err != nil {
		return err
	}
	slots := service.Slots{Store: serviceStore, RAM: serviceRAM, Key: pub, Gateway: gateway, Switch: func(slot string) error { return selectService(slot, before) }}
	if restore {
		slot, err := slots.Restore()
		if slot == "" {
			slot = "embedded"
		}
		fmt.Println("S1 selected service", slot)
		return err
	}
	// Do not hold the maintenance lock across a stalled pipe or an upload.
	info, err := os.Stdin.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > 2<<20 {
		return errors.New("expected local service package file")
	}
	if !upgradeSpaceAvailable(serviceStore, info.Size()) {
		return errors.New("insufficient service storage")
	}
	seq, err := slots.Install(os.Stdin, args[1], active)
	if err == nil {
		fmt.Printf("S1 accepted service sequence=%d\n", seq)
	}
	return err
}
