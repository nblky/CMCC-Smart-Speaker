// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"encoding/json"
	"errors"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"cmcc-sl1/webui/internal/s1upgrade"
)

const setupAddr = "192.168.76.1"
const setupProgram = "/opt/sl1-web/provision-ap"
const s1SetupProgram = "/opt/sl1-web/s1-provision-ap"
const setupReady = "/run/sl1-setup-ap/ready"
const setupWindow = 10 * time.Minute

var s1Provision struct {
	sync.Mutex
	networks []map[string]any
	result   string
	joinID   string
	origin   string
	ip       string
	expires  time.Time
	deadline *time.Timer
	manual   bool // guarded by radioMu, like the AP deadline
}

var speakerHostLabel = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?$`)

func speakerLocalHost() string {
	name, err := os.Hostname()
	if err != nil || !speakerHostLabel.MatchString(name) {
		return ""
	}
	return name + ".local"
}

func setupConnectPolicy() string {
	if host := speakerLocalHost(); host != "" {
		return "; connect-src 'self' http://" + host
	}
	return ""
}

func stationIPv4() string {
	iface, err := net.InterfaceByName("wlan0")
	if err != nil {
		return ""
	}
	addrs, _ := iface.Addrs()
	for _, addr := range addrs {
		ip, _, _ := net.ParseCIDR(addr.String())
		if ip.To4() != nil && ip.IsGlobalUnicast() && ip.String() != setupAddr {
			return ip.String()
		}
	}
	return ""
}

func provisionS1AtBoot() {
	// hostapd survives a Web service restart, but the BlueZ registration
	// belongs to the old D-Bus connection. Restore it only for the time left.
	radioMu.Lock()
	if info, err := os.Stat(setupReady); err == nil {
		defer radioMu.Unlock()
		if s1Provision.deadline != nil || s1Provision.manual {
			return
		}
		remaining := min(setupWindow, time.Until(info.ModTime().Add(setupWindow)))
		armProvisionTimeout(remaining)
		if remaining <= 0 {
			return
		}
		if err := startS1Improv(); err != nil {
			log.Printf("restore Improv BLE: %v", err)
		}
		return
	}
	radioMu.Unlock()
	nand := s1upgrade.KernelOption("root=ubi0:rootfs") || (model == "CMCC-SL1" && s1upgrade.KernelOption("root=/dev/ubiblock0_0"))
	if configDir != "/run/sl1-config" || !(nand || (model == "MINI-S1" && s1upgrade.KernelOption("root=ubi0:system"))) {
		return
	}
	profile := filepath.Join(configDir, "wpa.conf")
	if strings.Contains(read(profile), "network={") {
		return
	}
	for range 20 {
		if exists("/run/sl1-bt/ready") {
			break
		}
		time.Sleep(500 * time.Millisecond)
	}
	radioMu.Lock()
	defer radioMu.Unlock()
	if s1Provision.manual || strings.Contains(read(profile), "network={") {
		return
	}
	if err := openProvisioning(); err != nil {
		log.Printf("S1 initial provisioning: %v", err)
	}
}

func setupClient(r *http.Request) bool {
	local, ok := r.Context().Value(http.LocalAddrContextKey).(*net.TCPAddr)
	peer, _, err := net.SplitHostPort(r.RemoteAddr)
	ip := net.ParseIP(peer).To4()
	return ok && err == nil && local.IP.Equal(net.ParseIP(setupAddr)) && ip != nil &&
		ip[0] == 192 && ip[1] == 168 && ip[2] == 76 && exists(setupReady)
}

// The AP and station share one radio. Restore the AP if joining the new
// network fails, including when submission came over the USB cable.
func boardSetupProgram() string {
	if model == "CMCC-S1" || model == "MINI-S1" {
		return s1SetupProgram
	}
	return setupProgram
}
func switchWifi(ssid, pass string) error {
	program := boardSetupProgram()
	viaAP := exists(setupReady)
	if viaAP {
		if _, err := command(15, program, "stop"); err != nil {
			return err
		}
	}
	playS1Prompt("net_connecting")
	if err := joinWifi(ssid, pass); err != nil {
		if viaAP {
			if _, restoreErr := command(15, program, "start"); restoreErr != nil {
				log.Print("could not restore setup AP")
			}
		}
		return err
	}
	cancelProvisionTimeout()
	return nil
}

func startS1Provisioning() error {
	return setProvisioning(true)
}

func setProvisioning(enable bool) error {
	if !radioMu.TryLock() {
		return errors.New("radio busy")
	}
	defer radioMu.Unlock()
	s1Provision.manual = true
	if !enable {
		return stopProvisioning()
	}
	return openProvisioning()
}

// Serialize AP transitions, scans and joins with radioMu. A timer that has
// already fired can still be waiting for the lock when another session opens.
func cancelProvisionTimeout() {
	if s1Provision.deadline != nil {
		s1Provision.deadline.Stop()
		s1Provision.deadline = nil
	}
}

func stopProvisioning() error {
	stopS1Improv()
	if exists(setupReady) {
		if _, err := command(18, boardSetupProgram(), "stop"); err != nil {
			return errors.New("could not restore Wi-Fi station")
		}
	}
	cancelProvisionTimeout()
	return nil
}

func openProvisioning() error {
	if exists(setupReady) {
		now := time.Now()
		if err := os.Chtimes(setupReady, now, now); err != nil {
			return err
		}
		armProvisionTimeout(setupWindow)
		return startS1Improv()
	}
	if wlanSwitchPath() != "" {
		if err := setStationRadio(true); err != nil {
			return err
		}
	}
	networks, _ := scanWifi()
	_, apErr := command(15, boardSetupProgram(), "start")
	bleErr := startS1Improv()
	if apErr != nil && bleErr != nil {
		return errors.Join(apErr, bleErr)
	}
	// One deadline owns both transports, including BLE-only fallback.
	armProvisionTimeout(setupWindow)
	if apErr != nil {
		log.Printf("S1 setup AP: %v", apErr)
		playS1Prompt("net_config_mode")
		return nil
	}
	if bleErr != nil {
		log.Printf("S1 Improv BLE: %v", bleErr)
	}
	s1Provision.Lock()
	s1Provision.networks = networks
	s1Provision.result = ""
	s1Provision.joinID = ""
	s1Provision.Unlock()
	playS1Prompt("net_config_mode")
	return nil
}

func armProvisionTimeout(delay time.Duration) {
	cancelProvisionTimeout()
	var timer *time.Timer
	timer = time.AfterFunc(delay, func() {
		radioMu.Lock()
		defer radioMu.Unlock()
		if s1Provision.deadline == timer {
			if err := stopProvisioning(); err != nil {
				log.Printf("setup AP timeout: %v", err)
			}
		}
	})
	s1Provision.deadline = timer
}

func serveS1Provision(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; frame-ancestors 'none'; form-action 'self'"+setupConnectPolicy())
	if r.Host != setupAddr {
		if r.Method == "GET" || r.Method == "HEAD" {
			http.Redirect(w, r, "http://"+setupAddr+"/", http.StatusFound)
		} else {
			fail(w, 403, "invalid origin")
		}
		return
	}
	switch {
	case (r.Method == "GET" || r.Method == "HEAD") && (r.URL.Path == "/" || r.URL.Path == "/s1-provision.js" || r.URL.Path == "/wifi-result.js"):
		name := "s1-provision.html"
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if r.URL.Path != "/" {
			name = strings.TrimPrefix(r.URL.Path, "/")
			w.Header().Set("Content-Type", "application/javascript")
		}
		page, _ := assets.ReadFile("assets/" + name)
		_, _ = w.Write(page)
	case r.Method == "GET" && r.URL.Path == "/setup-wifi":
		s1Provision.Lock()
		defer s1Provision.Unlock()
		reply(w, 200, map[string]any{"name": read(setupReady), "networks": s1Provision.networks, "result": s1Provision.result})
	case r.Method == "POST" && r.URL.Path == "/setup-wifi":
		joinS1Provision(w, r)
	case r.URL.Path == "/setup-result":
		serveSetupResult(w, r)
	case (r.Method == "GET" || r.Method == "HEAD") && !strings.HasPrefix(r.URL.Path, "/api/"):
		http.Redirect(w, r, "/", http.StatusFound)
	default:
		http.NotFound(w, r)
	}
}

func joinS1Provision(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("X-SL1-Request") != "1" ||
		(r.Header.Get("Origin") != "" && r.Header.Get("Origin") != "http://"+setupAddr) ||
		r.Header.Get("Content-Type") != "application/json" {
		fail(w, 403, "invalid origin")
		return
	}
	var request input
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&request); err != nil {
		fail(w, 400, "invalid JSON")
		return
	}
	if err := checkProfile(request.Name, request.Password); err != nil {
		fail(w, 400, err.Error())
		return
	}
	if !radioMu.TryLock() {
		fail(w, 409, "radio busy")
		return
	}
	acceptWifiJoin(w, r, request.Name, request.Password)
}

// The caller holds radioMu. Deliver the acknowledgement before wlan0 changes
// network and keep the lock until the change, including any rollback, finishes.
func acceptRadioChange(w http.ResponseWriter, result any, change func()) {
	reply(w, http.StatusAccepted, result)
	if f, ok := w.(http.Flusher); ok {
		f.Flush()
	}
	go func() {
		defer radioMu.Unlock()
		time.Sleep(time.Second)
		change()
	}()
}

func acceptWifiJoin(w http.ResponseWriter, r *http.Request, ssid, password string) {
	id := randomID()
	s1Provision.Lock()
	s1Provision.joinID = id
	s1Provision.origin = "http://" + r.Host
	s1Provision.expires = time.Now().Add(3 * time.Minute)
	s1Provision.result, s1Provision.ip = "joining", ""
	s1Provision.Unlock()
	acceptRadioChange(w, map[string]any{"joining": true, "host": speakerLocalHost(), "id": id}, func() {
		err := switchWifi(ssid, password)
		s1Provision.Lock()
		if err == nil {
			s1Provision.result, s1Provision.ip = "connected", stationIPv4()
		} else {
			s1Provision.result = "failed"
		}
		s1Provision.Unlock()
		if err != nil {
			playS1Prompt("net_failed")
		} else {
			stopS1Improv()
			playS1Prompt("net_connected")
		}
	})
}

// Only the page that submitted this join may read its result across origins.
func serveSetupResult(w http.ResponseWriter, r *http.Request) {
	s1Provision.Lock()
	defer s1Provision.Unlock()
	origin := r.Header.Get("Origin")
	if r.Method != http.MethodGet || s1Provision.joinID == "" || r.URL.Query().Get("id") != s1Provision.joinID ||
		!time.Now().Before(s1Provision.expires) || (origin != "" && origin != s1Provision.origin) {
		http.NotFound(w, r)
		return
	}
	if origin != "" {
		w.Header().Set("Access-Control-Allow-Origin", origin)
		w.Header().Set("Vary", "Origin")
	}
	reply(w, 200, map[string]string{"result": s1Provision.result, "ip": s1Provision.ip})
}
