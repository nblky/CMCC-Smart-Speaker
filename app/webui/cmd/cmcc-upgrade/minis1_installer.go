// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"bytes"
	"context"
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

	"cmcc-speaker/webui/internal/fwupgrade"
)

const miniInstallerMode = "cmcc_mini_s1_installer=1"
const miniStockLoaderSize = 1 << 20
const miniInstallerEraseBlockSize = 128 << 10
const miniStockLoaderMarch2019 = "b9259db7cf38ac26d88f95c67d285a73c14e626e48dfabcba2fb2498c1a5d709"

// The May build uses the same partition offsets and SPL boot selection.
// Its "recoverry" partition name matches the SPL's four-byte "reco" lookup.
const miniStockLoaderMay2019 = "06fd66e80644ce2665126e2af87b78e3a58e7ffb3f59273c7af6a985653362b5"
const miniInstallerRecovery = "/etc/minis1-recovery.uImage"

type installerPartition struct {
	path   string
	usable int64
}

type miniInstallerProgress struct {
	Stage     string `json:"stage"`
	Installed string `json:"installed,omitempty"`
	Error     string `json:"error,omitempty"`
}

func miniInstallerPartitions() (map[string]installerPartition, error) {
	partitions := make(map[string]installerPartition)
	for _, spec := range []struct {
		name     string
		mib      int64
		writable bool
	}{{"uboot", 1, false}, {"nv", 1, false}, {"kernel", 8, true}, {"recovery", 16, true}, {"system", 74, true}, {"userdata", 24, false}} {
		size := spec.mib << 20
		path, err := fwupgrade.Partition(spec.name, size)
		if err != nil {
			return nil, err
		}
		dir := filepath.Join("/sys/class/mtd", filepath.Base(path))
		flags, err := strconv.ParseUint(fwupgrade.Read(filepath.Join(dir, "flags")), 0, 64)
		if err != nil || (flags&0x400 != 0) != spec.writable {
			return nil, fmt.Errorf("unexpected %s partition permissions", spec.name)
		}
		bad, err := strconv.ParseInt(fwupgrade.Read(filepath.Join(dir, "bad_blocks")), 10, 64)
		if err != nil || bad < 0 || bad >= size/miniInstallerEraseBlockSize ||
			fwupgrade.Read(filepath.Join(dir, "ecc_failures")) != "0" {
			return nil, fmt.Errorf("invalid NAND status for %s", spec.name)
		}
		partitions[spec.name] = installerPartition{path, size - bad*miniInstallerEraseBlockSize}
	}
	return partitions, nil
}

func readMiniInstallerBootloader(part installerPartition) ([]byte, error) {
	cmd := exec.Command("nanddump", "--bb=padbad", "-q", "-l", strconv.Itoa(miniStockLoaderSize), part.path)
	cmd.Stderr = os.Stderr
	data, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("read CMCC-MINI S1I factory bootloader: %w", err)
	}
	if len(data) != miniStockLoaderSize ||
		fwupgrade.Read(filepath.Join("/sys/class/mtd", filepath.Base(part.path), "ecc_failures")) != "0" {
		return nil, errors.New("incomplete or uncorrectable CMCC-MINI S1I factory bootloader read")
	}
	return data, nil
}

func supportedMiniInstallerBootloader(uboot installerPartition, hash string) bool {
	return uboot.usable == miniStockLoaderSize &&
		(hash == miniStockLoaderMarch2019 || hash == miniStockLoaderMay2019)
}

func miniInstallerBootSelection(uboot installerPartition, bootloaderHash string) error {
	if !supportedMiniInstallerBootloader(uboot, bootloaderHash) {
		return errors.New("unrecognized CMCC-MINI S1I factory bootloader")
	}
	requested, err := fwupgrade.MiniS1RecoveryRequested()
	if err != nil {
		return fmt.Errorf("could not read boot selection in nv: %w", err)
	}
	if requested {
		return errors.New("nv requests Recovery, expected normal boot")
	}
	return nil
}

func serveMiniS1Installer() error {
	if !fwupgrade.KernelOption(miniInstallerMode) || fwupgrade.Read("/proc/1/comm") != "init" {
		return errors.New("first installation requires the separate CMCC-MINI S1I RAM installer")
	}
	partitions, preflight := miniInstallerPartitions()
	var bootloader []byte
	if preflight == nil {
		bootloader, preflight = readMiniInstallerBootloader(partitions["uboot"])
	}
	if preflight == nil {
		hash := sha256.Sum256(bootloader)
		preflight = miniInstallerBootSelection(partitions["uboot"], hex.EncodeToString(hash[:]))
	}
	server := &http.Server{
		Addr:              miniS1RecoveryAddress + ":80",
		Handler:           miniS1InstallerHandler(partitions, preflight, bootloader),
		ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 5 * time.Minute,
	}
	return server.ListenAndServe()
}

func miniS1InstallerHandler(partitions map[string]installerPartition, preflight error, bootloader []byte) http.Handler {
	var work sync.Mutex
	var stage atomic.Value
	stage.Store(miniInstallerProgress{Stage: "idle"})
	report := func(next string) { stage.Store(miniInstallerProgress{Stage: next}) }
	backups := make(map[string]string)
	backupErrors := make(map[string]string)
	version := ""
	bootloaderHash := ""
	if len(bootloader) != 0 {
		hash := sha256.Sum256(bootloader)
		bootloaderHash = hex.EncodeToString(hash[:])
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /installer", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		status := map[string]any{
			"model": fwupgrade.MiniS1Model, "protocol": 2, "installed": version,
			"backups": backups, "backupResume": true, "backupErrors": backupErrors,
		}
		if preflight != nil {
			status["preflightError"] = preflight.Error()
		}
		if bootloaderHash != "" {
			status["ubootSHA256"] = bootloaderHash
			status["ubootBadBlocks"] = (miniStockLoaderSize - partitions["uboot"].usable) / miniInstallerEraseBlockSize
		}
		_ = json.NewEncoder(w).Encode(status)
	})
	mux.HandleFunc("GET /backup/{name}", func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("name")
		part, ok := partitions[name]
		if !ok || name == "userdata" {
			http.NotFound(w, r)
			return
		}
		var offset int64
		var err error
		if value := r.URL.Query().Get("offset"); value != "" {
			offset, err = strconv.ParseInt(value, 10, 64)
			if err != nil || offset < 0 {
				http.Error(w, "Invalid backup offset", http.StatusBadRequest)
				return
			}
		}
		delete(backups, name)
		delete(backupErrors, name)
		var sum string
		switch name {
		case "kernel", "recovery", "nv", "uboot":
			sum, err = backupMiniNAND(r.Context(), w, part, offset)
		case "system":
			sum, err = backupMiniVolume(w, part, offset)
		default:
			http.NotFound(w, r)
			return
		}
		if fwupgrade.Read(filepath.Join("/sys/class/mtd", filepath.Base(part.path), "ecc_failures")) != "0" {
			err = errors.New("NAND reported an uncorrectable ECC read")
		}
		if err != nil {
			backupErrors[name] = err.Error()
			return
		}
		backups[name] = sum
	})
	install := func(w http.ResponseWriter, r *http.Request) {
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
		if r.ContentLength <= 0 || r.ContentLength > fwupgrade.MiniS1RAMUploadLimit || r.Header.Get("Content-Type") != "application/octet-stream" {
			http.Error(w, "Upload a CMCC-MINI S1I package of up to 48 MiB", http.StatusBadRequest)
			return
		}
		installed, err := installMiniS1FromRAM(http.MaxBytesReader(w, r.Body, fwupgrade.MiniS1RAMUploadLimit), partitions, r.URL.Path == "/recovery-only", report)
		if err != nil {
			stage.Store(miniInstallerProgress{Stage: "failed", Error: err.Error()})
			fmt.Fprintln(os.Stderr, err)
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		version = installed
		stage.Store(miniInstallerProgress{Stage: "complete", Installed: version})
		fmt.Fprintln(w, version)
	}
	mux.HandleFunc("POST /install", install)
	mux.HandleFunc("POST /recovery-only", install)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, _, _ := net.SplitHostPort(r.RemoteAddr)
		if host != "192.168.78.2" || (r.Host != miniS1RecoveryAddress && r.Host != miniS1RecoveryAddress+":80") ||
			r.Header.Get("X-CMCC-Installer") != "1" {
			http.Error(w, "Use the CMCC-MINI S1I USB installer", http.StatusForbidden)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		if r.Method == http.MethodGet && r.URL.Path == "/progress" {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(stage.Load())
			return
		}
		if r.Method == http.MethodGet && r.URL.Path == "/diagnostic/install-log" {
			file, err := os.Open("/run/minis1-installer.log")
			if err != nil {
				http.Error(w, "Installer log unavailable", http.StatusNotFound)
				return
			}
			defer file.Close()
			info, err := file.Stat()
			if err != nil {
				http.Error(w, "Installer log unavailable", http.StatusInternalServerError)
				return
			}
			const tail = 16 << 10
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			_, _ = io.Copy(w, io.NewSectionReader(file, max(info.Size()-tail, 0), tail))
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

type miniBackupStream struct {
	http.ResponseWriter
	skip, remaining int64
}

func (s *miniBackupStream) Write(data []byte) (int, error) {
	if int64(len(data)) > s.remaining {
		return 0, errors.New("backup exceeded the expected length")
	}
	// Offsets count bytes in the logical backup, after NAND bad blocks are skipped.
	skip := min(int64(len(data)), s.skip)
	s.skip -= skip
	s.remaining -= int64(len(data))
	if skip == int64(len(data)) {
		return len(data), nil
	}
	_ = http.NewResponseController(s.ResponseWriter).SetWriteDeadline(time.Now().Add(45 * time.Second))
	n, err := s.ResponseWriter.Write(data[skip:])
	return int(skip) + n, err
}

func streamMiniBackup(w http.ResponseWriter, size, offset int64, read func(io.Writer) error) (string, error) {
	if offset >= size {
		http.Error(w, "Backup offset is outside the partition", http.StatusBadRequest)
		return "", errors.New("backup offset is outside the partition")
	}
	w.Header().Set("Content-Length", strconv.FormatInt(size-offset, 10))
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("X-Backup-Offset", strconv.FormatInt(offset, 10))
	defer http.NewResponseController(w).SetWriteDeadline(time.Time{})
	digest := sha256.New()
	stream := &miniBackupStream{ResponseWriter: w, skip: offset, remaining: size}
	if err := read(io.MultiWriter(stream, digest)); err != nil {
		return "", err
	}
	if stream.remaining != 0 {
		return "", io.ErrUnexpectedEOF
	}
	return hex.EncodeToString(digest.Sum(nil)), nil
}

func backupMiniNAND(ctx context.Context, w http.ResponseWriter, part installerPartition, offset int64) (string, error) {
	return streamMiniBackup(w, part.usable, offset, func(out io.Writer) error {
		dump := exec.CommandContext(ctx, "nanddump", "--bb=skipbad", "-q", part.path)
		var stderr bytes.Buffer
		dump.Stderr = &stderr
		dump.Stdout = out
		if err := dump.Run(); err != nil {
			detail := strings.TrimSpace(stderr.String())
			return fmt.Errorf("NAND backup of %s: %w %s", part.path, err, detail[:min(len(detail), 512)])
		}
		return nil
	})
}

func backupMiniVolume(w http.ResponseWriter, part installerPartition, offset int64) (string, error) {
	volume, err := systemVolume(part.path, "system", 1)
	if err != nil {
		return "", err
	}
	dir := filepath.Join("/sys/class/ubi", filepath.Base(volume))
	reserved := fwupgrade.Read(filepath.Join(dir, "reserved_ebs"))
	blocks, err := strconv.ParseInt(reserved, 10, 64)
	// The factory volume can reserve more blocks than the release image limit.
	maxBlocks := part.usable / miniInstallerEraseBlockSize
	if err != nil || blocks <= 0 || blocks > maxBlocks {
		return "", fmt.Errorf("CMCC-MINI S1I system volume reserved_ebs=%q outside NAND capacity (1–%d)", reserved, maxBlocks)
	}
	file, err := os.Open(volume)
	if err != nil {
		return "", err
	}
	defer file.Close()
	size := blocks * 126976
	return streamMiniBackup(w, size, offset, func(out io.Writer) error {
		_, err := io.CopyN(out, file, size)
		return err
	})
}

func installMiniS1FromRAM(r io.Reader, parts map[string]installerPartition, recoveryOnly bool, report func(string)) (string, error) {
	report("verify_package")
	file, err := os.CreateTemp("/tmp", "minis1-install-*.tar.gz")
	if err != nil {
		return "", err
	}
	defer os.Remove(file.Name())
	defer file.Close()
	checked, err := fwupgrade.OpenMiniS1(io.TeeReader(r, file))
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
	if fwupgrade.Read(filepath.Join("/sys/class/ubi", ubi, "ro_mode")) != "0" {
		return "", errors.New("system volume is read-only")
	}
	recovery, err := os.ReadFile(miniInstallerRecovery)
	if err != nil {
		return "", err
	}
	if int64(len(recovery)) > parts["recovery"].usable || fwupgrade.VerifyMiniS1Recovery(recovery) != nil {
		return "", errors.New("invalid bundled CMCC-MINI S1I Recovery")
	}
	if recoveryOnly {
		// A transition uses the exact same kernel and system as its release.
		// Never turn a failed migration check into a full first installation.
		report("verify_kernel")
		if err := verifyBoot(parts["kernel"].path, m.Boot); err != nil {
			return "", fmt.Errorf("transition kernel does not match: %w", err)
		}
		report("verify_system")
		dev, err := os.Open(volume)
		if err != nil {
			return "", err
		}
		defer dev.Close()
		if err := verifyBytes(dev, m.System); err != nil {
			return "", fmt.Errorf("transition system does not match: %w", err)
		}
		if err := writeMiniInstallerRecovery(parts["recovery"].path, recovery, report); err != nil {
			return "", err
		}
		report("sync")
		return m.Version, fwupgrade.Run(nil, "sync")
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return "", err
	}
	p, err := fwupgrade.OpenMiniS1(file)
	if err != nil {
		return "", err
	}
	if p.Manifest.ID != m.ID {
		return "", errors.New("firmware changed after verification")
	}
	if err := writeMiniInstallerRecovery(parts["recovery"].path, recovery, report); err != nil {
		return "", err
	}
	if err := writeFirmware(p, volume, parts["kernel"].path, true, report); err != nil {
		return "", err
	}
	report("sync")
	if err := fwupgrade.Run(nil, "sync"); err != nil {
		return "", err
	}
	return m.Version, nil
}

func writeMiniInstallerRecovery(device string, data []byte, report func(string)) error {
	size := int64(len(data))
	digest := sha256.Sum256(data)
	// Permit another attempt after a completed Recovery write.
	image := fwupgrade.Image{Bytes: size, SHA256: hex.EncodeToString(digest[:])}
	report("check_recovery")
	if verifyBoot(device, image) == nil {
		return nil
	}
	fmt.Println("Writing CMCC-MINI S1I Recovery")
	report("write_recovery")
	if err := fwupgrade.Run(nil, "flash_erase", "-q", device, "0", "0"); err != nil {
		return err
	}
	if err := fwupgrade.Run(bytes.NewReader(data), "nandwrite", "-q", "-p", "--input-size="+strconv.FormatInt(size, 10), device, "-"); err != nil {
		return err
	}
	report("verify_recovery")
	return verifyBoot(device, image)
}
