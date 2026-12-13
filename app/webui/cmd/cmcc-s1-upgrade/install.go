// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"cmcc-sl1/webui/internal/s1upgrade"
)

func install(mini bool) error {
	return installPackage(mini, "")
}

func installPackage(mini bool, packagePath string) error {
	mode, testMode := s1upgrade.RecoveryMode, "cmcc_s1_recovery_test=1"
	staged, publicKey := s1upgrade.StagedPath, s1upgrade.PublicKey
	bootName, volumeName := "boot", "rootfs"
	bootSize, systemSize := int64(s1upgrade.BootLimit), int64(98<<20)
	requested, setRequest, open := s1upgrade.RecoveryRequested, s1upgrade.SetRecoveryRequest, s1upgrade.Open
	if mini {
		mode, testMode = s1upgrade.MiniS1RecoveryMode, "cmcc_mini_s1_recovery_test=1"
		staged, publicKey = s1upgrade.MiniS1StagedPath, s1upgrade.MiniS1PublicKey
		bootName, volumeName = "kernel", "system"
		bootSize, systemSize = s1upgrade.MiniS1BootLimit, 74<<20
		requested, setRequest, open = s1upgrade.MiniS1RecoveryRequested, s1upgrade.SetMiniS1RecoveryRequest, s1upgrade.OpenMiniS1
	}
	if !s1upgrade.KernelOption(mode) || s1upgrade.KernelOption(testMode) ||
		s1upgrade.Read("/proc/1/comm") != "init" {
		return errors.New("installation requires the standalone NAND recovery")
	}
	wanted, err := requested()
	if err != nil {
		return err
	}
	if !wanted {
		return errors.New("no firmware upgrade boot request")
	}
	pending := filepath.Join(staged, "pending")
	id := s1upgrade.Read(pending)
	if id == "" {
		return errors.New("no confirmed firmware upgrade")
	}
	key, err := os.ReadFile(publicKey)
	if err != nil {
		return err
	}
	stagedPackage := filepath.Join(staged, "package.tar.gz")
	if packagePath == "" {
		packagePath = stagedPackage
	}
	f, err := os.Open(packagePath)
	if err != nil {
		return err
	}
	defer f.Close()
	verified, err := open(f, key)
	if err != nil {
		return fmt.Errorf("confirmed firmware package could not be opened: %w", err)
	}
	m := verified.Manifest
	if id != m.ID {
		return errors.New("confirmed firmware package changed")
	}
	if err := verified.Walk(nil, nil); err != nil {
		return fmt.Errorf("confirmed firmware package could not be verified: %w", err)
	}
	system, err := s1upgrade.Partition("system", systemSize)
	if err != nil {
		return err
	}
	boot, err := s1upgrade.Partition(bootName, bootSize)
	if err != nil {
		return err
	}
	if mini {
		dir := filepath.Join("/sys/class/mtd", filepath.Base(boot))
		badBlocks, err := strconv.ParseInt(s1upgrade.Read(filepath.Join(dir, "bad_blocks")), 10, 64)
		if err != nil || badBlocks < 0 || m.Boot.Bytes > bootSize-badBlocks*131072 {
			return errors.New("kernel image exceeds usable MINI-S1 NAND")
		}
	}
	volume, err := systemVolume(system, volumeName, m.System.Bytes)
	if err != nil {
		return err
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	p, err := open(f, key)
	if err != nil {
		return err
	}
	if p.Manifest.ID != id {
		return errors.New("firmware changed after verification")
	}
	if mini {
		if err := s1upgrade.WriteState(filepath.Join(staged, "writing"), id+"\n"); err != nil {
			return err
		}
	}
	if err := writeFirmware(p, volume, boot, mini, func(string) {}); err != nil {
		return err
	}
	if err := s1upgrade.WriteState(filepath.Join(staged, "installed"), m.Version+"\n"); err != nil {
		return err
	}
	if err := setRequest(false); err != nil {
		return err
	}
	// Once the boot request is clear, the installed system is authoritative.
	if err := os.Remove(pending); err != nil {
		fmt.Fprintln(os.Stderr, err)
	}
	if err := os.Remove(stagedPackage); err != nil && !errors.Is(err, os.ErrNotExist) {
		fmt.Fprintln(os.Stderr, err)
	}
	if mini {
		if err := os.Remove(filepath.Join(staged, "writing")); err != nil && !errors.Is(err, os.ErrNotExist) {
			fmt.Fprintln(os.Stderr, err)
		}
	}
	return nil
}

func writeFirmware(p *s1upgrade.Package, volume, boot string, mini bool, report func(string)) error {
	return p.Walk(
		func(image s1upgrade.Image, r io.Reader) error {
			fmt.Println("Updating system rootfs")
			report("write_system")
			if err := s1upgrade.Run(r, "ubiupdatevol", "-s", strconv.FormatInt(image.Bytes, 10), volume, "-"); err != nil {
				return err
			}
			dev, err := os.Open(volume)
			if err != nil {
				return err
			}
			defer dev.Close()
			report("verify_system")
			return verifyBytes(dev, image)
		},
		func(image s1upgrade.Image, r io.Reader) error {
			fmt.Println("Updating boot image")
			report("write_kernel")
			size := strconv.FormatInt(image.Bytes, 10)
			if err := s1upgrade.Run(nil, "flash_erase", "-q", boot, "0", "0"); err != nil {
				return err
			}
			args := []string{"-q", "--input-size=" + size}
			if mini {
				args = append(args, "-p")
			}
			if err := s1upgrade.Run(r, "nandwrite", append(args, boot, "-")...); err != nil {
				return err
			}
			report("verify_kernel")
			return verifyBoot(boot, image)
		})
}

func systemVolume(mtd, name string, size int64) (string, error) {
	mtdNumber := strings.TrimPrefix(filepath.Base(mtd), "mtd")
	attached, err := filepath.Glob("/sys/class/ubi/ubi[0-9]*/mtd_num")
	if err != nil {
		return "", err
	}
	found := false
	for _, entry := range attached {
		found = found || s1upgrade.Read(entry) == mtdNumber
	}
	if !found {
		if err := s1upgrade.Run(nil, "ubiattach", "-m", mtdNumber, "-O", "2048", "/dev/ubi_ctrl"); err != nil {
			return "", err
		}
	}
	volumes, err := filepath.Glob("/sys/class/ubi/ubi[0-9]*_[0-9]*/name")
	if err != nil {
		return "", err
	}
	for _, entry := range volumes {
		dir := filepath.Dir(entry)
		node := filepath.Base(dir)
		ubi := strings.SplitN(node, "_", 2)[0]
		if s1upgrade.Read(filepath.Join("/sys/class/ubi", ubi, "mtd_num")) != mtdNumber ||
			s1upgrade.Read(entry) != name {
			continue
		}
		blocks, _ := strconv.ParseInt(s1upgrade.Read(filepath.Join(dir, "reserved_ebs")), 10, 64)
		usable, _ := strconv.ParseInt(s1upgrade.Read(filepath.Join(dir, "usable_eb_size")), 10, 64)
		if size > blocks*usable || usable != 0x1f000 {
			return "", errors.New("firmware exceeds usable system rootfs volume")
		}
		return "/dev/" + node, nil
	}
	return "", errors.New("system rootfs volume unavailable")
}

func verifyBytes(r io.Reader, image s1upgrade.Image) error {
	hash := sha256.New()
	if _, err := io.CopyN(hash, r, image.Bytes); err != nil {
		return err
	}
	if !strings.EqualFold(hex.EncodeToString(hash.Sum(nil)), image.SHA256) {
		return errors.New("NAND image readback SHA-256 mismatch")
	}
	return nil
}

func verifyBoot(boot string, image s1upgrade.Image) error {
	cmd := exec.Command("nanddump", "--bb=skipbad", "-q", "-l", strconv.FormatInt(image.Bytes, 10), boot)
	cmd.Stderr = os.Stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	verified := verifyBytes(out, image)
	_, _ = io.Copy(io.Discard, out)
	return errors.Join(verified, cmd.Wait())
}
