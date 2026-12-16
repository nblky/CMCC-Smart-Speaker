// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"errors"
	"net"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
)

const receiverDir = "/run/cmcc-receiver-settings"

var receiverMu sync.Mutex
var hostLabel = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?$`)
var receiverDefaults = map[string]string{
	"airplay.enabled": "on", "airplay.name": "",
	"dlna.enabled": boardValue("CMCC_DLNA_DEFAULT", "on"), "dlna.name": "", "ntp.server": "ntp.aliyun.com",
}

func defaultReceiverName(feature string) string {
	if name, err := command(2, "/opt/cmcc-web/default-receiver-name", feature); err == nil && validName(name) {
		return name
	}
	label := map[string]string{"speaker": "Speaker", "airplay": "AirPlay", "dlna": "DLNA"}[feature]
	return strings.ReplaceAll(strings.TrimPrefix(model, "CMCC-"), " ", "-") + "-" + label
}

func receiverOption(key string) string {
	if v := read(filepath.Join(receiverDir, key)); v != "" {
		return v
	}
	if key == "airplay.name" || key == "dlna.name" {
		return defaultReceiverName(strings.TrimSuffix(key, ".name"))
	}
	return receiverDefaults[key]
}
func receiverSettings() map[string]any {
	prefs := map[string]any{"dlnaInstalled": exists("/usr/bin/gmediarender"), "airplayInstalled": exists("/usr/bin/shairport-sync")}
	prefs["defaults"] = map[string]string{"bluetooth.name": defaultReceiverName("speaker"), "airplay.name": defaultReceiverName("airplay"), "dlna.name": defaultReceiverName("dlna")}
	for k := range receiverDefaults {
		prefs[k] = receiverOption(k)
	}
	return prefs
}

func validNTPHost(s string) bool {
	if net.ParseIP(s) != nil {
		return true
	}
	if s == "" || len(s) > 253 {
		return false
	}
	for _, label := range strings.Split(strings.TrimSuffix(s, "."), ".") {
		if !hostLabel.MatchString(label) {
			return false
		}
	}
	return true
}

func applyReceiverOption(key string) error {
	switch key {
	case "ntp.server":
		_, err := command(8, "/opt/cmcc-web/network-time")
		return err
	case "dlna.name", "dlna.enabled":
		seconds, _ := strconv.Atoi(boardValue("CMCC_DLNA_START_TIMEOUT", "8"))
		_, err := command(max(14, seconds+6), "/opt/cmcc-dlna/service", "apply")
		return err
	default:
		if service := "/opt/cmcc-airplay/service"; exists(service) {
			_, err := command(16, service, "apply")
			return err
		}
		// Exiting the receiver triggers the existing group supervisor, which
		// withdraws the old advertisement and reads the saved switch and name.
		files, _ := filepath.Glob("/proc/[0-9]*/comm")
		for _, file := range files {
			if read(file) != "shairport-sync" {
				continue
			}
			pid, err := strconv.Atoi(filepath.Base(filepath.Dir(file)))
			if err != nil {
				return err
			}
			if err = syscall.Kill(pid, syscall.SIGTERM); err != nil && err != syscall.ESRCH {
				return err
			}
		}
		return nil
	}
}

func setReceiverOption(key, value string) error {
	if _, ok := receiverDefaults[key]; !ok {
		return errors.New("unknown setting")
	}
	value = strings.TrimSpace(value)
	switch key {
	case "ntp.server":
		if !validNTPHost(value) {
			return errors.New("enter an NTP hostname or IP address")
		}
	case "airplay.name", "dlna.name":
		if !validName(value) || (key == "airplay.name" && strings.Contains(value, "%")) {
			return errors.New("invalid receiver name")
		}
	default:
		if value != "on" && value != "off" {
			return errors.New("use on or off")
		}
	}
	receiverMu.Lock()
	defer receiverMu.Unlock()
	if storageUnavailable {
		return errors.New("settings storage unavailable")
	}
	old := receiverOption(key)
	if old == value {
		return nil
	}
	if err := saveSettingAt(receiverDir, key, []byte(value+"\n")); err != nil {
		return err
	}
	if err := applyReceiverOption(key); err != nil {
		restoreErr := saveSettingAt(receiverDir, key, []byte(old+"\n"))
		if restoreErr == nil {
			restoreErr = applyReceiverOption(key)
		}
		return errors.Join(err, restoreErr)
	}
	return nil
}
