// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"strings"
	"syscall"

	"cmcc-speaker/webui/internal/fwupgrade"
)

const (
	dataDir  = "/run/cmcc-s1-data"
	payload  = "/usr/share/cmcc-s1/migration/recovery.img"
	lockPath = "/run/cmcc-s1-migration.lock"
)

// Filled by the migration packager, never from an HTTP request or SSH argument.
var bootBytes, bootSHA, targetSHA, legacyLabel string

type nand struct {
	recovery, boot, misc, miscSHA string
	bootLen                       int
}

// Recovery and misc must be readable in full. Boot was installed by nandwrite
// with bad-block skipping, so only the logical boot.img needs to fit.
func checkCapacity(name, raw string, size, required int) error {
	bad, err := strconv.ParseUint(raw, 10, 32)
	if err != nil || bad > uint64(size/eraseBlock) {
		return fmt.Errorf("%s NAND invalid bad_blocks=%q", name, raw)
	}
	if usable := size - int(bad)*eraseBlock; usable < required {
		return fmt.Errorf("%s NAND bad_blocks=%d, %d usable bytes, need %d", name, bad, usable, required)
	}
	return nil
}

func partition(name string, offset, size, required int) (string, string, error) {
	node, err := fwupgrade.Partition(name, int64(size))
	if err != nil {
		return "", "", err
	}
	base := "/sys/class/mtd/" + filepath.Base(node) + "/"
	if got := fwupgrade.Read(base + "offset"); got != strconv.Itoa(offset) {
		return "", "", fmt.Errorf("%s NAND offset=%q, expected %d", name, got, offset)
	}
	if got := fwupgrade.Read(base + "type"); got != "nand" {
		return "", "", fmt.Errorf("%s MTD type=%q, expected nand", name, got)
	}
	if required > 0 {
		if err := checkCapacity(name, fwupgrade.Read(base+"bad_blocks"), size, required); err != nil {
			return "", "", err
		}
	}
	return node, fwupgrade.Read(base + "flags"), nil
}

func inspect() (*nand, bool, error) {
	if os.Geteuid() != 0 || fwupgrade.Read("/proc/device-tree/model") != "China Mobile CMCC-S1\x00" || !fwupgrade.KernelOption("root=ubi0:rootfs") || fwupgrade.KernelOption(fwupgrade.RecoveryMode) || len(bootSHA) != 64 || len(targetSHA) != 64 || len(legacyLabel) != 16 {
		return nil, false, errors.New("requires the CMCC-S1 NAND migration system")
	}
	mounts := "\n" + fwupgrade.Read("/proc/mounts")
	if !strings.Contains(mounts, "\nubi0:rootfs / ubifs ") || !strings.Contains(mounts, "\nubi1:data "+dataDir+" ubifs rw,") {
		return nil, false, errors.New("persistent system and data volumes required")
	}
	if _, err := os.Stat("/run/cmcc-settings-ready"); err != nil {
		return nil, false, err
	}
	length, err := strconv.Atoi(bootBytes)
	if err != nil || length <= page || length > fwupgrade.BootLimit || length%page != 0 {
		return nil, false, errors.New("invalid migration boot image size")
	}
	d := &nand{bootLen: length}
	var flags string
	d.recovery, flags, err = partition("recovery", 0x01400000, capacity, capacity)
	if err != nil {
		return nil, false, err
	}
	if flags != "0x0" && flags != "0x400" {
		return nil, false, errors.New("unknown Recovery flags")
	}
	d.boot, _, err = partition("boot", 0x02400000, fwupgrade.BootLimit, d.bootLen)
	if err != nil {
		return nil, false, err
	}
	d.misc, _, err = partition("misc", 0x01000000, 2<<20, 2<<20)
	if err != nil {
		return nil, false, err
	}
	if _, _, err = partition("system", 0x03300000, 98<<20, 0); err != nil {
		return nil, false, err
	}
	if _, _, err = partition("data", 0x09500000, 107<<20, 0); err != nil {
		return nil, false, err
	}
	return d, flags == "0x400", nil
}

func dump(node string, size int) ([]byte, error) {
	cmd := exec.Command("/usr/sbin/nanddump", "-q", "--bb=skipbad", "-l", strconv.Itoa(size), node)
	buf := bytes.NewBuffer(make([]byte, 0, size+32768))
	cmd.Stdout = buf
	var diagnostics bytes.Buffer
	cmd.Stderr = &diagnostics
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("nanddump %s: %w %s", node, err, strings.TrimSpace(diagnostics.String()))
	}
	// Even in quiet mode mtd-utils can report ECC events on stderr. Keep
	// corrected bitflips out of the status protocol and fail on read errors.
	for _, line := range strings.Split(strings.TrimSpace(diagnostics.String()), "\n") {
		if line != "" && !(strings.HasPrefix(line, "ECC: ") && strings.Contains(line, " corrected bitflip(s) at offset ")) {
			return nil, fmt.Errorf("nanddump %s: %s", node, line)
		}
	}
	if buf.Len() != size {
		return nil, fmt.Errorf("NAND read from %s returned %d bytes, expected %d", node, buf.Len(), size)
	}
	return buf.Bytes(), nil
}

func (d *nand) readRecovery() ([]byte, error) { return dump(d.recovery, capacity) }

func (d *nand) checkBootAndMisc() error {
	for _, path := range []string{fwupgrade.StagedPath + "/pending", dataDir + "/.cmcc-settings-v2-reset"} {
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			return errors.New("pending firmware or reset request")
		}
	}
	misc, err := dump(d.misc, 2<<20)
	if err != nil {
		return err
	}
	if !bytes.Equal(misc[:32], make([]byte, 32)) || (d.miscSHA != "" && hash(misc) != d.miscSHA) {
		return errors.New("unexpected boot command or modified misc")
	}
	d.miscSHA = hash(misc)
	boot, err := dump(d.boot, d.bootLen)
	if err != nil {
		return err
	}
	if hash(boot) != bootSHA {
		return errors.New("migration boot.img SHA-256 mismatch")
	}
	return nil
}

func (d *nand) programRecovery(image []byte) error {
	node, flags, err := partition("recovery", 0x01400000, capacity, capacity)
	if err != nil {
		return err
	}
	if node != d.recovery || flags != "0x400" {
		return errors.New("Recovery no longer writable")
	}
	if err = d.checkBootAndMisc(); err != nil {
		return err
	}
	if err = fwupgrade.Run(nil, "/usr/sbin/flash_erase", "-q", node, "0", "0"); err != nil {
		return err
	}
	if err = fwupgrade.Run(bytes.NewReader(image), "/usr/sbin/nandwrite", "-q", "--input-size="+strconv.Itoa(len(image)), node, "-"); err != nil {
		return err
	}
	syscall.Sync()
	return nil
}

func run() (string, error) {
	install := len(os.Args) == 3 && os.Args[1] == "install" && os.Args[2] == "--confirm"
	status := len(os.Args) == 2 && os.Args[1] == "status"
	if !install && !status && !(len(os.Args) == 2 && os.Args[1] == "check") {
		return "", errors.New("usage: cmcc-s1-migrate status | check | install --confirm")
	}
	l, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return "", err
	}
	defer l.Close()
	if err = syscall.Flock(int(l.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return "", errors.New("Recovery operation busy")
	}
	if _, err := os.Lstat("/run/cmcc-s1-rebooting"); !os.IsNotExist(err) {
		return "", errors.New("system is restarting")
	}
	d, writable, err := inspect()
	if err != nil {
		return "", err
	}
	if status && writable {
		return "pending", nil
	}
	image, err := os.ReadFile(payload)
	if err != nil {
		return "", err
	}
	if len(image) < page || !fwupgrade.KernelOption(fmt.Sprintf("cmcc_s1_migrate=%s:%x:%s", targetSHA, image[576:596], legacyLabel)) {
		return "", errors.New("migration kernel and Recovery do not match")
	}
	if install {
		signal.Ignore(syscall.SIGHUP, syscall.SIGINT, syscall.SIGPIPE)
	}
	return migrate(d, dataDir+"/cmcc-recovery-backup", legacyLabel, image, targetSHA, writable, install)
}

func main() {
	debug.SetMemoryLimit(85 << 20)
	state, err := run()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Println(state)
}
