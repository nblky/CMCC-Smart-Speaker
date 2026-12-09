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

func install() error {
	if !s1upgrade.KernelOption(s1upgrade.RecoveryMode) ||
		s1upgrade.KernelOption("cmcc_s1_recovery_test=1") ||
		s1upgrade.Read("/proc/1/comm") != "init" {
		return errors.New("installation requires the standalone NAND recovery")
	}
	wanted, err := s1upgrade.RecoveryRequested()
	if err != nil {
		return err
	}
	if !wanted {
		return errors.New("no firmware upgrade boot request")
	}
	pending := filepath.Join(s1upgrade.StagedPath, "pending")
	id := s1upgrade.Read(pending)
	if id == "" {
		return errors.New("no confirmed firmware upgrade")
	}
	key, err := os.ReadFile(s1upgrade.PublicKey)
	if err != nil {
		return err
	}
	f, err := os.Open(filepath.Join(s1upgrade.StagedPath, "package.tar.gz"))
	if err != nil {
		return err
	}
	defer f.Close()
	m, err := s1upgrade.Verify(f, key)
	if err != nil || id != m.ID {
		return fmt.Errorf("confirmed firmware package could not be verified: %v", err)
	}
	system, err := s1upgrade.Partition("system", 98<<20)
	if err != nil {
		return err
	}
	boot, err := s1upgrade.Partition("boot", s1upgrade.BootLimit)
	if err != nil {
		return err
	}
	volume, err := systemVolume(system, m.System.Bytes)
	if err != nil {
		return err
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	p, err := s1upgrade.Open(f, key)
	if err != nil {
		return err
	}
	if p.Manifest.ID != id {
		return errors.New("firmware changed after verification")
	}
	if err := p.Walk(
		func(image s1upgrade.Image, r io.Reader) error {
			fmt.Println("Updating system rootfs")
			if err := s1upgrade.Run(r, "ubiupdatevol", "-s", strconv.FormatInt(image.Bytes, 10), volume, "-"); err != nil {
				return err
			}
			dev, err := os.Open(volume)
			if err != nil {
				return err
			}
			defer dev.Close()
			return verifyBytes(dev, image)
		},
		func(image s1upgrade.Image, r io.Reader) error {
			fmt.Println("Updating boot image")
			size := strconv.FormatInt(image.Bytes, 10)
			if err := s1upgrade.Run(nil, "flash_erase", "-q", boot, "0", "0"); err != nil {
				return err
			}
			if err := s1upgrade.Run(r, "nandwrite", "-q", "--input-size="+size, boot, "-"); err != nil {
				return err
			}
			return verifyBoot(boot, image)
		}); err != nil {
		return err
	}
	if err := s1upgrade.WriteState(filepath.Join(s1upgrade.StagedPath, "installed"), m.Version+"\n"); err != nil {
		return err
	}
	if err := s1upgrade.SetRecoveryRequest(false); err != nil {
		return err
	}
	// Once the boot request is clear, the installed system is authoritative.
	if err := os.Remove(pending); err != nil {
		fmt.Fprintln(os.Stderr, err)
	}
	if err := os.Remove(f.Name()); err != nil {
		fmt.Fprintln(os.Stderr, err)
	}
	return nil
}

func systemVolume(mtd string, size int64) (string, error) {
	mtdNumber := strings.TrimPrefix(filepath.Base(mtd), "mtd")
	if err := s1upgrade.Run(nil, "ubiattach", "-m", mtdNumber, "-O", "2048", "/dev/ubi_ctrl"); err != nil {
		return "", err
	}
	volumes, err := filepath.Glob("/sys/class/ubi/ubi[0-9]*_[0-9]*/name")
	if err != nil {
		return "", err
	}
	for _, name := range volumes {
		dir := filepath.Dir(name)
		node := filepath.Base(dir)
		ubi := strings.SplitN(node, "_", 2)[0]
		if s1upgrade.Read(filepath.Join("/sys/class/ubi", ubi, "mtd_num")) != mtdNumber ||
			s1upgrade.Read(name) != "rootfs" {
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
