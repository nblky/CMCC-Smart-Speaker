// SPDX-License-Identifier: GPL-2.0-only
package fwupgrade

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

const RecoveryMode = "cmcc_s1_recovery=1"

func Read(path string) string {
	b, _ := os.ReadFile(path)
	return strings.TrimSpace(string(b))
}

func KernelOption(option string) bool {
	for _, flag := range strings.Fields(Read("/proc/cmdline")) {
		if flag == option {
			return true
		}
	}
	return false
}

// Validate partition geometry before opening a device for writing.
func Partition(name string, size int64) (string, error) {
	nodes, err := filepath.Glob("/sys/class/mtd/mtd[0-9]*/name")
	if err != nil {
		return "", err
	}
	for _, node := range nodes {
		if Read(node) != name {
			continue
		}
		dir := filepath.Dir(node)
		actual, _ := strconv.ParseInt(Read(filepath.Join(dir, "size")), 10, 64)
		if actual != size || Read(filepath.Join(dir, "erasesize")) != "131072" ||
			Read(filepath.Join(dir, "writesize")) != "2048" {
			return "", fmt.Errorf("unexpected %s NAND geometry", name)
		}
		return "/dev/" + filepath.Base(dir), nil
	}
	return "", fmt.Errorf("%s partition unavailable", name)
}

// Recovery protocol IDs are independent of the toolchain and the builder.
const RecoveryLabel = "CMCC-S1-REC-v3"

func CheckRecovery() error {
	recovery, err := Partition("recovery", 16<<20)
	if err != nil {
		return err
	}
	h, err := output("nanddump", "--bb=skipbad", "-q", "-l", "2048", recovery)
	if err != nil {
		return err
	}
	if len(h) != 2048 || string(h[:8]) != "ANDROID!" ||
		binary.LittleEndian.Uint32(h[36:40]) != 2048 || binary.LittleEndian.Uint32(h[16:20]) == 0 ||
		string(bytes.TrimRight(h[48:64], "\x00")) != RecoveryLabel ||
		!bytes.Contains(h[64:576], []byte("cmcc_s1_recovery=1")) || bytes.Contains(h[64:576], []byte("cmcc_s1_recovery_test=")) {
		return errors.New("matching CMCC-S1 recovery is not installed")
	}
	_, err = Partition("misc", 2<<20)
	return err
}

func Run(input io.Reader, name string, args ...string) error {
	cmd := exec.Command(name, args...)
	cmd.Stdin = input
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	return nil
}

func output(name string, args ...string) ([]byte, error) {
	cmd := exec.Command(name, args...)
	cmd.Stderr = os.Stderr
	data, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	return data, nil
}

const recoveryCommand = "boot-recovery"

func miscBlock() (string, []byte, error) {
	misc, err := Partition("misc", 2<<20)
	if err != nil {
		return "", nil, err
	}
	block, err := output("nanddump", "--bb=skipbad", "-q", "-l", "131072", misc)
	if err != nil {
		return "", nil, err
	}
	if len(block) != 131072 {
		return "", nil, errors.New("short misc read")
	}
	return misc, block, nil
}

func RecoveryRequested() (bool, error) {
	_, block, err := miscBlock()
	if err != nil {
		return false, err
	}
	return string(bytes.TrimRight(block[:32], "\x00")) == recoveryCommand, nil
}

// The factory reads the command at the beginning of misc. Preserve the other
// boot-control fields in that eraseblock and leave every other block alone.
func SetRecoveryRequest(enable bool) error {
	misc, block, err := miscBlock()
	if err != nil {
		return err
	}
	command := block[:32]
	old := string(bytes.TrimRight(command, "\x00"))
	if enable && old != "" && old != recoveryCommand && !allFF(command) {
		return errors.New("misc already contains another boot command")
	}
	if !enable && old != recoveryCommand {
		return errors.New("firmware recovery boot command missing")
	}
	if enable && old == recoveryCommand {
		return nil
	}
	// Require the first physical eraseblock to be usable for this transaction.
	// Comparing padbad with skipbad avoids rewriting another block by mistake.
	physical, err := output("nanddump", "--bb=padbad", "-q", "-l", "131072", misc)
	if err != nil || !bytes.Equal(physical, block) || allFF(physical) {
		return errors.New("cannot verify the first physical misc eraseblock")
	}
	clear(command)
	if enable {
		copy(command, recoveryCommand)
	}
	if err := Run(nil, "flash_erase", "-q", "-N", misc, "0", "1"); err != nil {
		return err
	}
	if err := Run(bytes.NewReader(block), "nandwrite", "-q", "-N", "--input-size=131072", misc, "-"); err != nil {
		return err
	}
	_, found, err := miscBlock()
	if err != nil || !bytes.Equal(found, block) {
		return errors.New("misc command readback failed")
	}
	return nil
}

func allFF(value []byte) bool {
	for _, b := range value {
		if b != 0xff {
			return false
		}
	}
	return true
}

func SyncDirectory(path string) error {
	dir, err := os.Open(path)
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}

func WriteState(path, contents string) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".state-")
	if err != nil {
		return err
	}
	defer f.Close()
	defer os.Remove(f.Name())
	if _, err := io.WriteString(f, contents); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Rename(f.Name(), path); err != nil {
		return err
	}
	return SyncDirectory(filepath.Dir(path))
}
