// SPDX-License-Identifier: GPL-2.0-only
package fwupgrade

import (
	"bytes"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"path/filepath"
	"strconv"
)

const MiniS1RecoveryMode = "cmcc_mini_s1_recovery=1"
const MiniS1Data = "/run/cmcc-mini-s1-data"
const MiniS1StagedPath = MiniS1Data + "/cmcc-mini-s1/update"

const miniS1NVBlockSize = 131072
const miniS1NVBoot = 4
const miniS1NVStart = 12
const miniS1NVRecovery = 0x5a5a5a5a

const MiniS1RecoveryLabel = "CMCC-MINI-S1I-REC-v2"

func CheckMiniS1Recovery() error {
	nv, err := Partition("nv", 1<<20)
	if err != nil {
		return err
	}
	flags := Read(filepath.Join("/sys/class/mtd", filepath.Base(nv), "flags"))
	if flagBits, err := strconv.ParseUint(flags, 0, 32); err != nil || flagBits&0x400 == 0 {
		return errors.New("CMCC-MINI S1I nv is read-only")
	}
	device, err := Partition("recovery", 16<<20)
	if err != nil {
		return err
	}
	page, err := output("nanddump", "--bb=skipbad", "-q", "-l", "2048", device)
	if err != nil {
		return err
	}
	if len(page) != 2048 {
		return errors.New("short CMCC-MINI S1I recovery read")
	}
	return checkMiniS1RecoveryHeader(page[:64], int64(binary.BigEndian.Uint32(page[12:16]))+64)
}

func checkMiniS1RecoveryHeader(header []byte, size int64) error {
	if len(header) < 64 || string(bytes.TrimRight(header[32:64], "\x00")) != MiniS1RecoveryLabel {
		return errors.New("matching CMCC-MINI S1I recovery is unavailable")
	}
	if size > 16<<20 {
		return errors.New("CMCC-MINI S1I recovery exceeds its partition")
	}
	return checkMiniS1BootHeader(header[:64], size)
}

func VerifyMiniS1Recovery(image []byte) error {
	if err := checkMiniS1RecoveryHeader(image, int64(len(image))); err != nil {
		return err
	}
	if crc32.ChecksumIEEE(image[64:]) != binary.BigEndian.Uint32(image[24:28]) {
		return errors.New("CMCC-MINI S1I recovery CRC mismatch")
	}
	return nil
}

func MiniS1RecoveryRequested() (bool, error) {
	_, block, err := miniS1NVBlock()
	if err != nil {
		return false, err
	}
	return binary.LittleEndian.Uint32(block[miniS1NVBoot:]) == 1 &&
		binary.LittleEndian.Uint32(block[miniS1NVStart:]) == miniS1NVRecovery, nil
}

func miniS1NVBlock() (string, []byte, error) {
	nv, err := Partition("nv", 1<<20)
	if err != nil {
		return "", nil, err
	}
	size := strconv.Itoa(miniS1NVBlockSize)
	physical, err := output("nanddump", "--bb=padbad", "-q", "-l", size, nv)
	if err != nil {
		return "", nil, err
	}
	logical, err := output("nanddump", "--bb=skipbad", "-q", "-l", size, nv)
	if err != nil || len(physical) != miniS1NVBlockSize || !bytes.Equal(physical, logical) || allFF(physical) {
		return "", nil, errors.New("cannot verify the first CMCC-MINI S1I nv eraseblock")
	}
	return nv, physical, nil
}

// SPL selects recovery on cold boot when nv.boot is set and nv.start is
// 0x5a5a5a5a. Preserve the rest of the eraseblock and all other eraseblocks.
func SetMiniS1RecoveryRequest(enable bool) error {
	nv, block, err := miniS1NVBlock()
	if err != nil {
		return err
	}
	boot := binary.LittleEndian.Uint32(block[miniS1NVBoot:])
	start := binary.LittleEndian.Uint32(block[miniS1NVStart:])
	requested := boot == 1 && start == miniS1NVRecovery
	if !requested && (boot != 0 || start != 0) {
		return errors.New("CMCC-MINI S1I nv contains another boot request")
	}
	if enable == requested {
		return nil
	}
	boot, start = 0, 0
	if enable {
		boot, start = 1, miniS1NVRecovery
	}
	binary.LittleEndian.PutUint32(block[miniS1NVBoot:], boot)
	binary.LittleEndian.PutUint32(block[miniS1NVStart:], start)

	flags := Read(filepath.Join("/sys/class/mtd", filepath.Base(nv), "flags"))
	if flagBits, err := strconv.ParseUint(flags, 0, 32); err != nil || flagBits&0x400 == 0 {
		return errors.New("CMCC-MINI S1I nv is read-only")
	}
	if err := Run(nil, "flash_erase", "-q", "-N", nv, "0", "1"); err != nil {
		return err
	}
	if err := Run(bytes.NewReader(block), "nandwrite", "-q", "-N", "--input-size=131072", nv, "-"); err != nil {
		return err
	}
	_, actual, err := miniS1NVBlock()
	if err != nil || !bytes.Equal(actual, block) {
		return errors.New("CMCC-MINI S1I boot request readback mismatch")
	}
	return nil
}
