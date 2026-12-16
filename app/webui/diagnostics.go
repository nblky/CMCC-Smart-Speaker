// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	settingsMount = "/run/cmcc-config"
	settingsReady = "/run/cmcc-settings-ready"
	manualReport  = "diagnostic.txt"
	faultReport   = "boot-fault.txt"
	reportLimit   = 96 << 10
)

var reportMu sync.Mutex
var serviceLogs = []string{
	"/run/cmcc-web.log", "/run/cmcc-bt/bluealsa.log", "/run/cmcc-bt/aplay.log",
	"/run/cmcc-airplay/receiver.log", "/run/cmcc-dlna/renderer.log", "/run/cmcc-ha/voice.log",
	"/run/cmcc-ha/pulse.log", "/run/sl1-panel.log",
}

var privateLine = regexp.MustCompile(`(?i)password|passwd|passphrase|psk|ssid|secret|token|credential|authorization|cookie|private.key|command line|cmdline|://|@|\bkey[ =:]`)
var address = regexp.MustCompile(`(?i)\b(?:[0-9a-f]{2}[:-]){5}[0-9a-f]{2}\b|\b(?:\d{1,3}\.){3}\d{1,3}\b|\b(?:[0-9a-f]{0,4}:){4,}[0-9a-f]{0,4}\b`)
var bootError = regexp.MustCompile(`(?im)kernel panic|\bOops:|\bBUG:|out of memory:|UBIFS error|I/O error, dev|segfault at`)

func cleanKernel(text string) string {
	var b strings.Builder
	for _, line := range strings.Split(text, "\n") {
		if privateLine.MatchString(line) || len(line) > 1024 {
			continue
		}
		b.WriteString(address.ReplaceAllString(line, "[address]"))
		b.WriteByte('\n')
	}
	return b.String()
}

func tailText(s string, n int) string {
	if len(s) <= n {
		return s
	}
	_, tail, _ := strings.Cut(s[len(s)-n:], "\n")
	return tail
}

func readReportTail(path string, limit int64) string {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return ""
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return ""
	}
	if info.Size() > limit {
		if _, err := f.Seek(-limit, io.SeekEnd); err != nil {
			return ""
		}
	}
	b, _ := io.ReadAll(io.LimitReader(f, limit))
	return string(b)
}

// Service output can contain URLs, Wi-Fi names and transcripts. Never copy lines.
func serviceSummary(text string) string {
	text = strings.ToLower(text)
	var b strings.Builder
	for _, word := range []string{"error", "fail", "timeout", "denied", "underrun", "overrun", "disconnect", "panic", "fatal"} {
		fmt.Fprintf(&b, " %s=%d", word, strings.Count(text, word))
	}
	return b.String()
}

func currentReport(reason string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "CMCC Speaker OS %s (%s) | %s | %s\n%s\nUTC: %s\nUptime: %s\nSettings mounted: %t\n",
		firmwareVersion(), read("/etc/cmcc-profile"), model, reason, kernelDescription(),
		time.Now().UTC().Format(time.RFC3339), read("/proc/uptime"), exists(settingsReady))
	for _, path := range []string{"/proc/mtd", "/proc/partitions", "/proc/meminfo", "/proc/loadavg", "/proc/asound/cards", "/sys/firmware/cmcc_reset_reason"} {
		if text := read(path); text != "" {
			fmt.Fprintf(&b, "\n[%s]\n%s\n", path, tailText(text, 4096))
		}
	}
	for _, path := range serviceLogs {
		if exists(path) {
			fmt.Fprintf(&b, "\n[%s, last 64 KiB]%s\n", path, serviceSummary(readReportTail(path, 64<<10)))
		}
	}
	if model == "CMCC-S1" {
		if prev, _ := previousBootLog(); prev != "" {
			fmt.Fprintf(&b, "\n[pstore]\n%s", tailText(cleanKernel(prev), 24<<10))
		}
	}
	text, _ := diagnostics("log")
	fmt.Fprintf(&b, "\n[dmesg]\n%s", tailText(text, 40<<10))
	return b.String()[:min(b.Len(), reportLimit)]
}

func saveReport(name, reason string) error {
	if !exists(settingsReady) || !upgradeSpaceAvailable(settingsMount, reportLimit) {
		return errors.New("diagnostic storage unavailable or low on space")
	}
	if !cmccFirmwareCheckMu.TryLock() {
		return errors.New("firmware operation in progress")
	}
	defer cmccFirmwareCheckMu.Unlock()
	return saveSettingAt(settingsMount, name, []byte(currentReport(reason)))
}

func exportReport() string {
	text := currentReport("live")
	if exists(settingsReady) {
		for _, name := range []string{manualReport, faultReport} {
			if prev := readReportTail(filepath.Join(settingsMount, name), reportLimit); prev != "" {
				text += "\n\n[" + name + "]\n" + prev
			}
		}
	}
	return text
}

// S99 runs this check once, independently of the Web server. A normal boot
// must not replace the evidence left by a failed one.
func checkBoot() error {
	if read("/etc/cmcc-profile") != "dev" || !exists(settingsReady) {
		return nil
	}
	pid := read("/run/cmcc-web.pid")
	text, _ := command(3, "dmesg")
	if pid == "" || read("/proc/"+pid+"/comm") != "cmcc-web" {
		return saveReport(faultReport, "web service not running")
	}
	if bootError.MatchString(text) {
		return saveReport(faultReport, "kernel error during boot")
	}
	if model == "CMCC-S1" {
		if prev, _ := previousBootLog(); bootError.MatchString(prev) {
			return saveReport(faultReport, "pstore error")
		}
	}
	return nil
}

func diagnosticCommand(mode string) error {
	switch mode {
	case "export":
		_, err := io.WriteString(os.Stdout, exportReport())
		return err
	case "save":
		return saveReport(manualReport, "manual")
	case "check-boot":
		return checkBoot()
	}
	return errors.New("usage: cmcc-diagnostics [export|save|check-boot]")
}

// Keep service logs in RAM. Truncate in place so existing append descriptors
// continue to work without restarting the audio services.
func limitServiceLogs() {
	for range time.Tick(30 * time.Second) {
		for _, path := range serviceLogs {
			info, err := os.Lstat(path)
			if err != nil || !info.Mode().IsRegular() || info.Size() <= 256<<10 {
				continue
			}
			f, err := os.OpenFile(path, os.O_WRONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
			if err != nil {
				continue
			}
			if opened, err := f.Stat(); err == nil && os.SameFile(info, opened) {
				_ = f.Truncate(0)
			}
			f.Close()
		}
	}
}
