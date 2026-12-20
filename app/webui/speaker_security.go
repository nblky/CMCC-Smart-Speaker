// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"golang.org/x/crypto/ssh"
)

const cmccSSHConfig = "authorized_keys"
const cmccSSHModePrefix = "# cmcc-ssh "
const cmccDropbearInit = "/etc/init.d/S50dropbear"

var cmccSecurityMu sync.Mutex

func sharedSecurityBoard() bool { return sharedVoiceBoard() || model == miniModel }

func cmccWebScope() string {
	// Only the isolated, NAND-free trial image has a fixed USB-only policy.
	// Ignore obsolete web-listen preferences carried by normal upgrades.
	if rustMixer && configDir != runtimeDir {
		return "any"
	}
	if read(filepath.Join(configDir, "web-listen")) == "usb" {
		return "usb"
	}
	return "any"
}

func cmccSSHSettings(data []byte) (string, string) {
	header, keys, _ := strings.Cut(string(data), "\n")
	mode, ok := strings.CutPrefix(header, cmccSSHModePrefix)
	if !ok {
		mode, ok = strings.CutPrefix(header, "# cmcc-s1-ssh ") // pre-rename authorized_keys
	}
	if !ok {
		return "off", ""
	}
	switch mode {
	case "off", "usb", "any":
		return mode, strings.TrimSpace(keys)
	default:
		return "off", ""
	}
}

func cmccNormalizeSSHKeys(keys string) (string, error) {
	var result strings.Builder
	seen := make(map[string]bool)
	for i, line := range strings.Split(keys, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, comment, options, _, err := ssh.ParseAuthorizedKey([]byte(line))
		if err != nil || len(options) != 0 || len(line) > 2048 ||
			strings.ContainsAny(comment, "\r\x00") {
			return "", fmt.Errorf("line %d must contain one OpenSSH public key without options", i+1)
		}
		switch key.Type() {
		case ssh.KeyAlgoED25519, ssh.KeyAlgoRSA, ssh.KeyAlgoECDSA256, ssh.KeyAlgoECDSA384, ssh.KeyAlgoECDSA521:
		default:
			return "", fmt.Errorf("unsupported SSH public key type on line %d", i+1)
		}
		encoded := string(bytes.TrimSpace(ssh.MarshalAuthorizedKey(key)))
		if seen[encoded] {
			continue
		}
		seen[encoded] = true
		result.WriteString(encoded)
		if comment != "" {
			result.WriteByte(' ')
			result.WriteString(comment)
		}
		result.WriteByte('\n')
	}
	return result.String(), nil
}

func cmccSecurity(w http.ResponseWriter, r *http.Request) {
	if !session(r) {
		fail(w, 401, "login required")
		return
	}
	cmccSecurityMu.Lock()
	defer cmccSecurityMu.Unlock()
	viaUSB := usbClient(r)
	editable := !storageUnavailable && configDir != runtimeDir
	sshAvailable := exists("/usr/sbin/dropbear") && exists(cmccDropbearInit)
	sshPath := filepath.Join(configDir, cmccSSHConfig)
	settings, err := os.ReadFile(sshPath)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		fail(w, 500, "could not read SSH settings")
		return
	}
	if r.Method == http.MethodPost {
		if !editable {
			fail(w, 503, "persistent settings storage unavailable")
			return
		}
		var req struct {
			Web  *string `json:"web"`
			Mode string  `json:"mode"`
			Keys string  `json:"keys"`
		}
		if r.Header.Get("Content-Type") != "application/json" ||
			json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<10)).Decode(&req) != nil {
			fail(w, 400, "invalid security settings")
			return
		}
		if req.Web != nil {
			if rustMixer {
				fail(w, 400, "Web access scope is not configurable")
				return
			}
			if *req.Web != "usb" && *req.Web != "any" {
				fail(w, 400, "invalid Web access scope")
				return
			}
			if err := saveSetting("web-listen", []byte(*req.Web+"\n")); err != nil {
				fail(w, 500, "could not save Web access scope")
				return
			}
		} else {
			if !sshAvailable {
				fail(w, 409, "Dropbear is unavailable")
				return
			}
			if req.Mode != "off" && req.Mode != "usb" && req.Mode != "any" {
				fail(w, 400, "invalid SSH access scope")
				return
			}
			keys, err := cmccNormalizeSSHKeys(req.Keys)
			if err != nil {
				fail(w, 400, err.Error())
				return
			}
			if req.Mode != "off" && keys == "" {
				fail(w, 400, "add an SSH public key before enabling SSH")
				return
			}
			updated := []byte(cmccSSHModePrefix + req.Mode + "\n" + keys)
			if !bytes.Equal(updated, settings) {
				if err := saveSetting(cmccSSHConfig, updated); err != nil {
					fail(w, 500, "could not save SSH settings")
					return
				}
			}
			if _, err := command(10, cmccDropbearInit, "restart"); err != nil {
				if restoreErr := saveSetting(cmccSSHConfig, settings); restoreErr != nil {
					log.Printf("CMCC SSH settings restore: %v", restoreErr)
				} else if _, restartErr := command(10, cmccDropbearInit, "restart"); restartErr != nil {
					log.Printf("CMCC SSH service restore: %v", restartErr)
				}
				log.Printf("CMCC SSH restart: %v", err)
				fail(w, 500, "could not apply SSH settings")
				return
			}
			settings = updated
		}
	}
	mode, keys := cmccSSHSettings(settings)
	if !editable {
		keys = ""
	}
	pid, _ := strconv.Atoi(read("/run/cmcc-dropbear.pid"))
	bin, _ := os.Readlink(fmt.Sprintf("/proc/%d/exe", pid))
	reply(w, 200, map[string]any{
		"editable": editable, "usb": viaUSB, "web": cmccWebScope(),
		"sshAvailable": sshAvailable, "ssh": mode, "keys": keys,
		"sshRunning": pid > 1 && bin == "/usr/sbin/dropbear",
	})
}
