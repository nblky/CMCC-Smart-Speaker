// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"cmcc-sl1/webui/internal/s1upgrade"
)

const abErase = 131072
const abPage = 2048
const abVolume = "/dev/ubi5_0"

type abRecord struct{ generation, slot uint32 }

func (r abRecord) page() []byte {
	p := bytes.Repeat([]byte{0xff}, abPage)
	binary.LittleEndian.PutUint32(p, 0x31424153)
	binary.LittleEndian.PutUint32(p[4:], r.generation)
	binary.LittleEndian.PutUint32(p[8:], r.slot)
	binary.LittleEndian.PutUint32(p[12:], crc32.ChecksumIEEE(p[:12]))
	return p
}

func parseAB(p []byte) (abRecord, bool) {
	var r abRecord
	if len(p) != abPage || binary.LittleEndian.Uint32(p) != 0x31424153 || binary.LittleEndian.Uint32(p[12:]) != crc32.ChecksumIEEE(p[:12]) {
		return r, false
	}
	r = abRecord{binary.LittleEndian.Uint32(p[4:]), binary.LittleEndian.Uint32(p[8:])}
	return r, r.generation > 0 && (r.slot == 1 || r.slot == 2)
}

func abPageAt(path string, block uint32) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	p := make([]byte, abPage)
	_, err = f.ReadAt(p, int64(block)*abErase)
	return p, err
}

func abCommitted(ctrl string) (abRecord, error) {
	best := abRecord{0, 2}
	for i := uint32(0); i < 2; i++ {
		p, err := abPageAt(ctrl, i)
		if err != nil {
			return best, err
		}
		if candidate, ok := parseAB(p); ok && candidate.generation%2 == i && candidate.generation > best.generation {
			best = candidate
		}
	}
	return best, nil
}

func abStore(ctrl string, block uint32, r abRecord) error {
	ix := strconv.Itoa(int(block))
	if err := s1upgrade.Run(nil, "flash_erase", "-N", ctrl, ix, "1"); err != nil {
		return err
	}
	data := r.page()
	if err := s1upgrade.Run(bytes.NewReader(data), "nandwrite", "-N", "-q", "-s", strconv.Itoa(int(block)*abErase), ctrl, "-"); err != nil {
		return err
	}
	page, err := abPageAt(ctrl, block)
	if err != nil {
		return err
	}
	if !bytes.Equal(page, data) {
		return errors.New("SL1 boot record readback mismatch")
	}
	return nil
}

func abDT(name string) uint32 {
	data, _ := os.ReadFile("/proc/device-tree/chosen/cmcc,ab-" + name)
	if len(data) != 4 {
		return ^uint32(0)
	}
	return binary.BigEndian.Uint32(data)
}

type abDevice struct {
	slot             uint32
	boot, root, ctrl string
	committed        abRecord
}

func abPart(name string, start, size int, writable, raw bool) (string, error) {
	dev, err := s1upgrade.Partition(name, int64(size))
	if err != nil {
		return "", err
	}
	sys := "/sys/class/mtd/" + filepath.Base(dev) + "/"
	flags, err := strconv.ParseUint(read(sys+"flags"), 0, 32)
	if err != nil || read(sys+"offset") != strconv.Itoa(start) || (flags&0x400 != 0) != writable || (raw && read(sys+"bad_blocks") != "0") {
		return "", fmt.Errorf("unexpected %s offset, access or bad blocks", name)
	}
	return dev, nil
}

func abBoard() (abDevice, error) {
	d := abDevice{slot: abDT("slot")}
	if d.slot != 1 && d.slot != 2 {
		return d, errors.New("SL1 A/B U-Boot and system required")
	}
	if !bytes.Contains([]byte(read("/proc/device-tree/compatible")), []byte("cmcc,sl1\x00")) {
		return d, errors.New("incompatible board")
	}
	layouts := []struct {
		id         uint32
		boot, root int
	}{{1, 0x240000, 0x11c0000}, {2, 0x800000, 0x3ec0000}}
	for _, l := range layouts {
		inactive := l.id != d.slot
		boot, err := abPart(fmt.Sprintf("BOOTIMG%d", l.id), l.boot, 0x5c0000, inactive, true)
		if err != nil {
			return d, err
		}
		root, err := abPart(fmt.Sprintf("ROOTFS%d", l.id), l.root, 0x2d00000, inactive, false)
		if err != nil {
			return d, err
		}
		if inactive {
			d.boot, d.root = boot, root
			continue
		}
		if read("/sys/class/ubi/ubi0/mtd_num") != strings.TrimPrefix(root, "/dev/mtd") || !s1upgrade.KernelOption("root=/dev/ubiblock0_0") ||
			!s1upgrade.KernelOption(fmt.Sprintf("ubi.mtd=ROOTFS%d,2048", l.id)) || read("/sys/class/ubi/ubi0_0/type") != "static" || read("/sys/class/ubi/ubi0_0/name") != "rootfs" {
			return d, errors.New("active root volume does not match boot slot")
		}
		mounts := strings.Split(read("/proc/self/mountinfo"), "\n")
		ok := false
		for _, line := range mounts {
			fields := strings.Fields(line)
			if len(fields) > 6 && fields[4] == "/" && strings.Contains(line, " - squashfs ") && fields[2] == read("/sys/class/block/ubiblock0_0/dev") {
				ok = true
				break
			}
		}
		if !ok {
			return d, errors.New("active SquashFS mount does not match boot slot")
		}
	}
	var err error
	d.ctrl, err = abPart("SL1-BOOTCTRL", 0xe60000, 3*abErase, true, true)
	if err != nil {
		return d, err
	}
	d.committed, err = abCommitted(d.ctrl)
	return d, err
}

// A stock MISC backup established this layout on one unit. Check every byte
// before adopting the tail on another unit, including pages after the records.
func abBlankControl(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	buf := make([]byte, abErase)
	for i := 0; i < 3; i++ {
		if _, err := io.ReadFull(f, buf); err != nil {
			return err
		}
		if bytes.Count(buf, []byte{0xff}) != len(buf) {
			return errors.New("unrecognized data in SL1-BOOTCTRL; inspect this unit's MISC backup")
		}
	}
	return nil
}

func (d abDevice) ready() error {
	if storageUnavailable || configDir == runtimeDir {
		return errors.New("persistent SL1 settings unavailable")
	}
	if d.slot != d.committed.slot || d.committed.generation == ^uint32(0) {
		return errors.New("current slot has not passed boot confirmation")
	}
	if d.committed.generation == 0 {
		return abBlankControl(d.ctrl)
	}
	trial, err := abPageAt(d.ctrl, 2)
	if err != nil {
		return err
	}
	if pending, ok := parseAB(trial); ok && pending.generation == d.committed.generation+1 && pending.slot != d.slot {
		return errors.New("candidate is already armed for restart")
	}
	return nil
}

func verifyABReadback(path string, img s1upgrade.Image) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	if _, err = io.CopyN(h, f, img.Bytes); err != nil {
		return err
	}
	if hex.EncodeToString(h.Sum(nil)) != img.SHA256 {
		return errors.New("SL1 NAND readback mismatch")
	}
	return nil
}

func (d abDevice) writeBoot(img s1upgrade.Image, src io.Reader) error {
	data, err := io.ReadAll(io.LimitReader(src, img.Bytes+1))
	if err != nil {
		return err
	}
	if int64(len(data)) != img.Bytes || fmt.Sprintf("%x", sha256.Sum256(data)) != img.SHA256 {
		return errors.New("invalid signed FIT payload")
	}
	if err = s1upgrade.Run(nil, "flash_erase", "-N", d.boot, "0", "0"); err != nil {
		return err
	}
	if err = s1upgrade.Run(bytes.NewReader(data), "nandwrite", "-N", "-q", "-p", d.boot, "-"); err != nil {
		return err
	}
	return verifyABReadback(d.boot, img)
}

func (d abDevice) writeRoot(img s1upgrade.Image, src io.Reader) (err error) {
	num := strings.TrimPrefix(d.root, "/dev/mtd")
	entries, _ := filepath.Glob("/sys/class/ubi/ubi*/mtd_num")
	for _, entry := range entries {
		if read(entry) == num {
			return errors.New("inactive ROOTFS is attached to UBI")
		}
	}
	if _, err := os.Stat("/sys/class/ubi/ubi5"); !os.IsNotExist(err) {
		return errors.New("maintenance UBI device is busy")
	}
	if err = s1upgrade.Run(nil, "ubiformat", d.root, "-q", "-y", "-O", "2048"); err != nil {
		return err
	}
	if err = s1upgrade.Run(nil, "ubiattach", "/dev/ubi_ctrl", "-m", num, "-d", "5", "-O", "2048"); err != nil {
		return err
	}
	defer func() {
		e := s1upgrade.Run(nil, "ubidetach", "/dev/ubi_ctrl", "-m", num)
		if err == nil {
			err = e
		}
	}()
	if read("/sys/class/ubi/ubi5/mtd_num") != num {
		return errors.New("inactive UBI device mismatch")
	}
	size := strconv.FormatInt(img.Bytes, 10)
	if err = s1upgrade.Run(nil, "ubimkvol", "/dev/ubi5", "-n", "0", "-N", "rootfs", "-t", "static", "-s", size); err != nil {
		return err
	}
	if err = s1upgrade.Run(src, "ubiupdatevol", abVolume, "-s", size, "-"); err != nil {
		return err
	}
	return verifyABReadback(abVolume, img)
}

var sl1CheckedID string // guarded by s1FirmwareCheckMu

func sl1Firmware(w http.ResponseWriter, r *http.Request, install bool) {
	if !s1FirmwareCheckMu.TryLock() {
		fail(w, 409, "firmware operation in progress")
		return
	}
	defer s1FirmwareCheckMu.Unlock()
	d, err := abBoard()
	if err == nil {
		err = d.ready()
	}
	if err != nil {
		fail(w, 409, err.Error())
		return
	}
	key, _ := os.ReadFile(s1upgrade.SL1PublicKey)
	const limit = s1upgrade.SL1SystemLimit + s1upgrade.SL1BootLimit + 1<<20
	if r.Header.Get("Content-Type") != "application/octet-stream" || r.ContentLength <= 0 || r.ContentLength > limit {
		fail(w, 400, "invalid SL1 upload")
		return
	}
	body := http.MaxBytesReader(w, r.Body, limit)
	defer body.Close()
	p, err := s1upgrade.OpenSL1(body, key)
	if err != nil {
		fail(w, 400, err.Error())
		return
	}
	if !install {
		sl1CheckedID = ""
		if err = p.Walk(nil, nil); err != nil {
			fail(w, 400, err.Error())
			return
		}
		sl1CheckedID = p.Manifest.ID
		reply(w, 200, map[string]any{"id": sl1CheckedID, "package": p.Manifest, "installReady": true})
		return
	}
	if sl1CheckedID != p.Manifest.ID || r.URL.Query().Get("id") != sl1CheckedID {
		fail(w, 409, "verify the selected file first")
		return
	}
	sl1CheckedID = ""
	if d.committed.generation == 0 {
		// Persist the known-good B slot before the first write to A. A torn
		// candidate or confirmation can then be retried against this record.
		d.committed = abRecord{1, d.slot}
		if err = abStore(d.ctrl, 1, d.committed); err != nil {
			fail(w, 409, err.Error())
			return
		}
	}
	if err = p.Walk(d.writeRoot, d.writeBoot); err != nil {
		fail(w, 400, err.Error())
		return
	}
	next := abRecord{d.committed.generation + 1, 3 - d.slot}
	if err = abStore(d.ctrl, 2, next); err != nil {
		fail(w, 409, err.Error())
		return
	}
	reply(w, 202, true)
	queueS1Reboot()
}

// Only a serving web process with its intended SquashFS mounted may accept the trial.
func confirmSL1Trial() {
	if abDT("trial") != 1 || storageUnavailable || configDir == runtimeDir {
		return
	}
	key, err := os.ReadFile(s1upgrade.SL1PublicKey)
	if err != nil || len(key) != 32 {
		return
	}
	for i := 0; i < 50; i++ {
		c := http.Client{Timeout: time.Second}
		resp, err := c.Get("http://127.0.0.1/")
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == 200 || (resp.StatusCode == 403 && s1WebScope() == "usb") {
				break
			}
		}
		if i == 49 {
			return
		}
		time.Sleep(time.Second)
	}
	s1FirmwareCheckMu.Lock()
	defer s1FirmwareCheckMu.Unlock()
	d, err := abBoard()
	if err != nil {
		log.Print(err)
		return
	}
	if d.committed.generation == 0 || (d.committed.slot != d.slot && d.committed.generation == ^uint32(0)) {
		log.Print("missing or exhausted SL1 confirmation record")
		return
	}
	dog, err := os.OpenFile("/dev/watchdog0", os.O_WRONLY, 0)
	if err != nil {
		log.Print(err)
		return
	}
	defer dog.Close()
	if d.committed.slot != d.slot {
		next := abRecord{d.committed.generation + 1, d.slot}
		if err = abStore(d.ctrl, next.generation%2, next); err != nil {
			log.Print(err)
			return
		}
	}
	if _, err = dog.Write([]byte("V")); err != nil {
		log.Print(err)
	}
}

func sl1ABStatus() map[string]any {
	d, err := abBoard()
	if err == nil {
		err = d.ready()
	}
	key, _ := os.ReadFile(s1upgrade.SL1PublicKey)
	if err == nil && len(key) != 32 {
		err = errors.New("SL1 upgrade public key unavailable")
	}
	reason := ""
	if err != nil {
		reason = err.Error()
	}
	ready := err == nil
	mode := "unknown"
	if s1upgrade.KernelOption("root=/dev/ubiblock0_0") {
		mode = "nand"
	}
	if s1upgrade.KernelOption("rdinit=/init") {
		mode = "ram"
	}
	slot := ""
	if d.slot == 1 {
		slot = "A"
	} else if d.slot == 2 {
		slot = "B"
	}
	sizes := map[string]int64{}
	paths, _ := filepath.Glob("/sys/class/mtd/mtd[0-9]*/name")
	for _, p := range paths {
		label := read(p)
		field := map[string]string{"BOOTIMG2": "boot", "ROOTFS2": "system", "USRDATA": "data"}[label]
		if field != "" {
			v, _ := strconv.ParseInt(read(filepath.Join(filepath.Dir(p), "size")), 10, 64)
			sizes[field] = v
		}
	}
	kernel := read("/proc/sys/kernel/osrelease")
	if kernel == "" {
		out, _ := exec.Command("uname", "-r").Output()
		kernel = strings.TrimSpace(string(out))
	}
	return map[string]any{"kernel": kernel, "bootMode": mode, "slot": slot, "partitions": sizes,
		"settingsPersistent": configDir != runtimeDir, "upgrade": map[string]any{"signedUpload": true, "installReady": ready, "reason": reason, "installedVersion": read("/etc/sl1/release")}}
}
