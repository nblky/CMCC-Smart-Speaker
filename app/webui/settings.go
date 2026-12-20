// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/crypto/bcrypt"
)

const runtimeDir = "/run/cmcc-web"

var configDir = runtimeDir
var storageUnavailable bool
var webAuth loginConfig

type loginConfig struct {
	Scope    string
	Password string
	PINHash  string `json:",omitempty"`
}

// Replace the previous setting only after the new contents have reached storage.
func saveSetting(name string, data []byte) error {
	if storageUnavailable {
		return errors.New("persistent settings unavailable")
	}
	return saveSettingAt(configDir, name, data)
}

func saveSettingAt(dirPath, name string, data []byte) error {
	f, err := os.CreateTemp(dirPath, "."+name+"-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if err = os.Rename(f.Name(), filepath.Join(dirPath, name)); err != nil {
		return err
	}
	dir, err := os.Open(dirPath)
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}

func loadLogin(dir string) (loginConfig, error) {
	var cfg loginConfig
	b, err := os.ReadFile(filepath.Join(dir, "auth.json"))
	if err == nil {
		if json.Unmarshal(b, &cfg) != nil || !cfg.valid() {
			return cfg, errors.New("invalid web login configuration")
		}
		return cfg, nil
	}
	if !os.IsNotExist(err) {
		return cfg, err
	}
	// Retain credentials on older service bundles and RAM upgrades.
	b, err = os.ReadFile(filepath.Join(runtimeDir, "password"))
	if os.IsNotExist(err) {
		return loginConfig{Scope: "off"}, nil
	}
	if err != nil {
		return cfg, err
	}
	cfg = loginConfig{Scope: "all", Password: strings.TrimRight(string(b), "\r\n")}
	if exists(runtimeDir + "/usb-auto") {
		cfg.Scope = "wifi"
	}
	if !cfg.valid() {
		return cfg, errors.New("invalid existing web password")
	}
	return cfg, nil
}

func validPIN(s string) bool {
	return len(s) >= 6 && len(s) <= 12 && strings.Trim(s, "0123456789") == ""
}

func (cfg loginConfig) valid() bool {
	if cfg.PINHash != "" {
		cost, err := bcrypt.Cost([]byte(cfg.PINHash))
		return cfg.Scope == "wifi" && cfg.Password == "" && err == nil && cost == bcrypt.DefaultCost
	}
	if cfg.Scope == "off" {
		return cfg.Password == ""
	}
	return (cfg.Scope == "all" || cfg.Scope == "wifi") && len(cfg.Password) > 0 && len(cfg.Password) <= 100
}

func loginSettings() loginConfig {
	authMu.Lock()
	defer authMu.Unlock()
	return webAuth
}

// Caller holds authMu. Both the access scope and password change together.
func setLogin(cfg loginConfig) error {
	if !cfg.valid() {
		return errors.New("a password is required for this login mode")
	}
	b, err := json.Marshal(cfg)
	if err == nil {
		err = saveSetting("auth.json", b)
	}
	if err == nil {
		webAuth = cfg
		clear(sessions)
	}
	return err
}
