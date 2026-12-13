// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"cmcc-sl1/webui/internal/s1upgrade"
)

const miniInstallerMode = "cmcc_mini_s1_installer=1"
const miniStockLoaderSize = 1 << 20
const miniStockLoaderMarch2019 = "b9259db7cf38ac26d88f95c67d285a73c14e626e48dfabcba2fb2498c1a5d709"

// The May build uses the same partition offsets and SPL boot selection.
// Its "recoverry" partition name matches the SPL's four-byte "reco" lookup.
const miniStockLoaderMay2019 = "06fd66e80644ce2665126e2af87b78e3a58e7ffb3f59273c7af6a985653362b5"
const miniInstallerRecovery = "/etc/minis1-recovery.uImage"

type installerPartition struct {
	path   string
	usable int64
}

func miniInstallerPartitions() (map[string]installerPartition, error) {
	partitions := make(map[string]installerPartition)
	for _, spec := range []struct {
		name     string
		mib      int64
		writable bool
	}{{"uboot", 1, false}, {"nv", 1, false}, {"kernel", 8, true}, {"recovery", 16, true}, {"system", 74, true}, {"userdata", 24, false}} {
		size := spec.mib << 20
		path, err := s1upgrade.Partition(spec.name, size)
		if err != nil {
			return nil, err
		}
		dir := filepath.Join("/sys/class/mtd", filepath.Base(path))
		flags, err := strconv.ParseUint(s1upgrade.Read(filepath.Join(dir, "flags")), 0, 64)
		if err != nil || (flags&0x400 != 0) != spec.writable {
			return nil, fmt.Errorf("unexpected %s partition permissions", spec.name)
		}
		bad, err := strconv.ParseInt(s1upgrade.Read(filepath.Join(dir, "bad_blocks")), 10, 64)
		if err != nil || bad < 0 || bad >= size/131072 ||
			s1upgrade.Read(filepath.Join(dir, "ecc_failures")) != "0" {
			return nil, fmt.Errorf("invalid NAND status for %s", spec.name)
		}
		partitions[spec.name] = installerPartition{path, size - bad*131072}
	}
	return partitions, nil
}

func readMiniInstallerBootloader(part installerPartition) ([]byte, error) {
	cmd := exec.Command("nanddump", "--bb=padbad", "-q", "-l", strconv.Itoa(miniStockLoaderSize), part.path)
	cmd.Stderr = os.Stderr
	data, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("read MINI-S1 factory bootloader: %w", err)
	}
	if len(data) != miniStockLoaderSize ||
		s1upgrade.Read(filepath.Join("/sys/class/mtd", filepath.Base(part.path), "ecc_failures")) != "0" {
		return nil, errors.New("incomplete or uncorrectable MINI-S1 factory bootloader read")
	}
	return data, nil
}

func supportedMiniInstallerBootloader(uboot installerPartition, hash string) bool {
	return uboot.usable == miniStockLoaderSize &&
		(hash == miniStockLoaderMarch2019 || hash == miniStockLoaderMay2019)
}

func miniInstallerBootSelection(uboot installerPartition, bootloaderHash string) error {
	if !supportedMiniInstallerBootloader(uboot, bootloaderHash) {
		return errors.New("unrecognized MINI-S1 factory bootloader")
	}
	requested, err := s1upgrade.MiniS1RecoveryRequested()
	if err != nil {
		return fmt.Errorf("could not read boot selection in nv: %w", err)
	}
	if requested {
		return errors.New("nv requests Recovery, expected normal boot")
	}
	return nil
}

func serveMiniS1Installer() error {
	if !s1upgrade.KernelOption(miniInstallerMode) || s1upgrade.Read("/proc/1/comm") != "init" {
		return errors.New("first installation requires the separate MINI-S1 RAM installer")
	}
	partitions, preflight := miniInstallerPartitions()
	var bootloader, key []byte
	if preflight == nil {
		bootloader, preflight = readMiniInstallerBootloader(partitions["uboot"])
	}
	if preflight == nil {
		hash := sha256.Sum256(bootloader)
		preflight = miniInstallerBootSelection(partitions["uboot"], hex.EncodeToString(hash[:]))
	}
	if preflight == nil {
		key, preflight = os.ReadFile(s1upgrade.MiniS1PublicKey)
	}
	server := &http.Server{
		Addr:              miniS1RecoveryAddress + ":80",
		Handler:           miniS1InstallerHandler(partitions, key, preflight, bootloader),
		ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 5 * time.Minute,
	}
	return server.ListenAndServe()
}

func miniS1InstallerHandler(partitions map[string]installerPartition, key []byte, preflight error, bootloader []byte) http.Handler {
	var work sync.Mutex
	var stage atomic.Value
	stage.Store("idle")
	report := func(next string) { stage.Store(next) }
	backups := make(map[string]string)
	version := ""
	bootloaderHash := ""
	if len(bootloader) != 0 {
		hash := sha256.Sum256(bootloader)
		bootloaderHash = hex.EncodeToString(hash[:])
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /installer", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		status := map[string]any{"model": "MINI-S1", "protocol": 1, "backups": backups, "installed": version}
		if preflight != nil {
			status["preflightError"] = preflight.Error()
		}
		if bootloaderHash != "" {
			status["ubootSHA256"] = bootloaderHash
			status["ubootBadBlocks"] = (miniStockLoaderSize - partitions["uboot"].usable) / 131072
		}
		_ = json.NewEncoder(w).Encode(status)
	})
	mux.HandleFunc("GET /backup/{name}", func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("name")
		part := partitions[name]
		delete(backups, name)
		var sum string
		var err error
		switch name {
		case "kernel", "recovery", "nv", "uboot":
			sum, err = backupMiniNAND(w, part)
		case "system":
			sum, err = backupMiniVolume(w, part)
		default:
			http.NotFound(w, r)
			return
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return
		}
		if s1upgrade.Read(filepath.Join("/sys/class/mtd", filepath.Base(part.path), "ecc_failures")) == "0" {
			backups[name] = sum
		}
	})
	mux.HandleFunc("POST /install", func(w http.ResponseWriter, r *http.Request) {
		if version != "" {
			http.Error(w, "Firmware already installed", http.StatusConflict)
			return
		}
		for _, name := range []string{"kernel", "recovery", "system", "nv", "uboot"} {
			if backups[name] == "" || r.Header.Get("X-Backup-"+name) != backups[name] {
				http.Error(w, "Complete and verify the NAND backups before installing", http.StatusConflict)
				return
			}
		}
		if r.ContentLength <= 0 || r.ContentLength > s1upgrade.MiniS1RAMUploadLimit || r.Header.Get("Content-Type") != "application/octet-stream" {
			http.Error(w, "Upload a signed MINI-S1 package of up to 48 MiB", http.StatusBadRequest)
			return
		}
		installed, err := installMiniS1FromRAM(http.MaxBytesReader(w, r.Body, s1upgrade.MiniS1RAMUploadLimit), partitions, key, report)
		if err != nil {
			report("idle")
			fmt.Fprintln(os.Stderr, err)
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		version = installed
		report("complete")
		fmt.Fprintln(w, version)
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, _, _ := net.SplitHostPort(r.RemoteAddr)
		if host != "192.168.78.2" || (r.Host != miniS1RecoveryAddress && r.Host != miniS1RecoveryAddress+":80") ||
			r.Header.Get("X-CMCC-Installer") != "1" {
			http.Error(w, "Use the MINI-S1 USB installer", http.StatusForbidden)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		if r.Method == http.MethodGet && r.URL.Path == "/progress" {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"stage": stage.Load()})
			return
		}
		if r.Method == http.MethodGet && r.URL.Path == "/diagnostic/uboot" && bootloaderHash != "" {
			w.Header().Set("Content-Length", strconv.Itoa(len(bootloader)))
			w.Header().Set("Content-Type", "application/octet-stream")
			_, _ = w.Write(bootloader)
			return
		}
		if preflight != nil && (r.Method != http.MethodGet || r.URL.Path != "/installer") {
			http.Error(w, preflight.Error(), http.StatusServiceUnavailable)
			return
		}
		if !work.TryLock() {
			http.Error(w, "Another installer operation is running", http.StatusConflict)
			return
		}
		defer work.Unlock()
		mux.ServeHTTP(w, r)
	})
}

func backupMiniNAND(w http.ResponseWriter, part installerPartition) (string, error) {
	dump := exec.Command("nanddump", "--bb=skipbad", "-q", part.path)
	dump.Stderr = os.Stderr
	digest := sha256.New()
	w.Header().Set("Content-Length", strconv.FormatInt(part.usable, 10))
	w.Header().Set("Content-Type", "application/octet-stream")
	dump.Stdout = io.MultiWriter(w, digest)
	if err := dump.Run(); err != nil {
		return "", fmt.Errorf("NAND backup of %s: %w", part.path, err)
	}
	return hex.EncodeToString(digest.Sum(nil)), nil
}

func backupMiniVolume(w http.ResponseWriter, part installerPartition) (string, error) {
	volume, err := systemVolume(part.path, "system", 1)
	if err != nil {
		return "", err
	}
	dir := filepath.Join("/sys/class/ubi", filepath.Base(volume))
	blocks, err := strconv.ParseInt(s1upgrade.Read(filepath.Join(dir, "reserved_ebs")), 10, 64)
	if err != nil || blocks <= 0 || blocks > 581 {
		return "", errors.New("invalid size for the installed MINI-S1 system volume")
	}
	file, err := os.Open(volume)
	if err != nil {
		return "", err
	}
	defer file.Close()
	size := blocks * 126976
	digest := sha256.New()
	w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
	w.Header().Set("Content-Type", "application/octet-stream")
	if _, err := io.CopyN(io.MultiWriter(w, digest), file, size); err != nil {
		return "", err
	}
	return hex.EncodeToString(digest.Sum(nil)), nil
}

func installMiniS1FromRAM(r io.Reader, parts map[string]installerPartition, key []byte, report func(string)) (string, error) {
	report("verify_package")
	file, err := os.CreateTemp("/tmp", "minis1-install-*.tar.gz")
	if err != nil {
		return "", err
	}
	defer os.Remove(file.Name())
	defer file.Close()
	checked, err := s1upgrade.OpenMiniS1(io.TeeReader(r, file), key)
	if err != nil {
		return "", err
	}
	if err := checked.Walk(nil, nil); err != nil {
		return "", err
	}
	m := checked.Manifest
	if m.Boot.Bytes > parts["kernel"].usable {
		return "", errors.New("kernel image exceeds usable NAND")
	}
	volume, err := systemVolume(parts["system"].path, "system", m.System.Bytes)
	if err != nil {
		return "", err
	}
	ubi := strings.SplitN(filepath.Base(volume), "_", 2)[0]
	if s1upgrade.Read(filepath.Join("/sys/class/ubi", ubi, "ro_mode")) != "0" {
		return "", errors.New("system volume is read-only")
	}
	recovery, err := os.ReadFile(miniInstallerRecovery)
	if err != nil {
		return "", err
	}
	if len(recovery) < 64 || int64(len(recovery)) > parts["recovery"].usable ||
		string(bytes.TrimRight(recovery[32:64], "\x00")) != s1upgrade.MiniS1RecoveryLabel(key) {
		return "", errors.New("invalid bundled MINI-S1 Recovery")
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return "", err
	}
	p, err := s1upgrade.OpenMiniS1(file, key)
	if err != nil {
		return "", err
	}
	if err := writeMiniInstallerRecovery(parts["recovery"].path, recovery, report); err != nil {
		return "", err
	}
	if err := writeFirmware(p, volume, parts["kernel"].path, true, report); err != nil {
		return "", err
	}
	report("sync")
	if err := s1upgrade.Run(nil, "sync"); err != nil {
		return "", err
	}
	return m.Version, nil
}

func writeMiniInstallerRecovery(device string, data []byte, report func(string)) error {
	size := int64(len(data))
	digest := sha256.Sum256(data)
	// Permit another attempt after a completed Recovery write.
	image := s1upgrade.Image{Bytes: size, SHA256: hex.EncodeToString(digest[:])}
	report("verify_recovery")
	if verifyBoot(device, image) == nil {
		return nil
	}
	fmt.Println("Writing MINI-S1 Recovery")
	report("write_recovery")
	if err := s1upgrade.Run(nil, "flash_erase", "-q", device, "0", "0"); err != nil {
		return err
	}
	if err := s1upgrade.Run(bytes.NewReader(data), "nandwrite", "-q", "-p", "--input-size="+strconv.FormatInt(size, 10), device, "-"); err != nil {
		return err
	}
	report("verify_recovery")
	return verifyBoot(device, image)
}
