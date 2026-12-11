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

const s1SSHConfig = "authorized_keys"
const s1SSHModePrefix = "# cmcc-s1-ssh "
const s1DropbearInit = "/etc/init.d/S50dropbear"

var s1SecurityMu sync.Mutex

func sharedSecurityBoard() bool { return sharedVoiceBoard() || model == "MINI-S1" }

func s1WebScope() string {
	if read(filepath.Join(configDir, "web-listen")) == "usb" {
		return "usb"
	}
	return "any"
}

func s1SSHSettings(data []byte) (string, string) {
	header, keys, _ := strings.Cut(string(data), "\n")
	mode, ok := strings.CutPrefix(header, s1SSHModePrefix)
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

func s1NormalizeSSHKeys(keys string) (string, error) {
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

func s1Security(w http.ResponseWriter, r *http.Request) {
	if !session(r) {
		fail(w, 401, "login required")
		return
	}
	s1SecurityMu.Lock()
	defer s1SecurityMu.Unlock()
	viaUSB := usbClient(r)
	editable := viaUSB && !storageUnavailable && configDir != runtimeDir
	sshAvailable := exists("/usr/sbin/dropbear") && exists(s1DropbearInit)
	sshPath := filepath.Join(configDir, s1SSHConfig)
	settings, err := os.ReadFile(sshPath)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		fail(w, 500, "could not read SSH settings")
		return
	}
	if r.Method == http.MethodPost {
		if !editable {
			fail(w, 403, "open the USB management address to change security settings")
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
			keys, err := s1NormalizeSSHKeys(req.Keys)
			if err != nil {
				fail(w, 400, err.Error())
				return
			}
			if req.Mode != "off" && keys == "" {
				fail(w, 400, "add an SSH public key before enabling SSH")
				return
			}
			updated := []byte(s1SSHModePrefix + req.Mode + "\n" + keys)
			if !bytes.Equal(updated, settings) {
				if err := saveSetting(s1SSHConfig, updated); err != nil {
					fail(w, 500, "could not save SSH settings")
					return
				}
			}
			if _, err := command(10, s1DropbearInit, "restart"); err != nil {
				if restoreErr := saveSetting(s1SSHConfig, settings); restoreErr != nil {
					log.Printf("S1 SSH settings restore: %v", restoreErr)
				} else if _, restartErr := command(10, s1DropbearInit, "restart"); restartErr != nil {
					log.Printf("S1 SSH service restore: %v", restartErr)
				}
				log.Printf("S1 SSH restart: %v", err)
				fail(w, 500, "could not apply SSH settings")
				return
			}
			settings = updated
		}
	}
	mode, keys := s1SSHSettings(settings)
	if !editable {
		keys = ""
	}
	pid, _ := strconv.Atoi(read("/run/cmcc-s1-dropbear.pid"))
	bin, _ := os.Readlink(fmt.Sprintf("/proc/%d/exe", pid))
	reply(w, 200, map[string]any{
		"editable": editable, "usb": viaUSB, "web": s1WebScope(),
		"sshAvailable": sshAvailable, "ssh": mode, "keys": keys,
		"sshRunning": pid > 1 && bin == "/usr/sbin/dropbear",
	})
}
