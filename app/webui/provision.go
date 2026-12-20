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

	"cmcc-speaker/webui/internal/fwupgrade"
)

const setupAddr = "192.168.76.1"
const setupProgram = "/opt/cmcc-web/provision-ap"
const setupReady = "/run/cmcc-setup-ap/ready"
const setupWindow = 10 * time.Minute

var cmccProvision struct {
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

func speakerHostName() string {
	name, err := os.Hostname()
	if err != nil || !speakerHostLabel.MatchString(name) {
		return ""
	}
	return name
}

func speakerLocalHost() string {
	name := speakerHostName()
	if name == "" {
		return ""
	}
	return name + ".local"
}

func allowedSpeakerHost(host string) bool {
	if host == "" {
		return false
	}
	name := speakerHostName()
	if name == "" {
		return false
	}
	return strings.EqualFold(host, name) ||
		strings.EqualFold(host, name+".local") ||
		strings.EqualFold(host, name+".lan")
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

func provisionCMCCAtBoot() {
	// hostapd survives a Web service restart, but the BlueZ registration
	// belongs to the old D-Bus connection. Restore it only for the time left.
	radioMu.Lock()
	if info, err := os.Stat(setupReady); err == nil {
		defer radioMu.Unlock()
		if cmccProvision.deadline != nil || cmccProvision.manual {
			return
		}
		remaining := min(setupWindow, time.Until(info.ModTime().Add(setupWindow)))
		armProvisionTimeout(remaining)
		if remaining <= 0 {
			return
		}
		if err := startCMCCImprov(); err != nil {
			log.Printf("restore Improv BLE: %v", err)
		}
		return
	}
	radioMu.Unlock()
	nand := fwupgrade.KernelOption("root=ubi0:rootfs") || (model == "CMCC-SL1" && fwupgrade.KernelOption("root=/dev/ubiblock0_0"))
	if configDir != "/run/cmcc-config" || !(nand || (model == miniModel && fwupgrade.KernelOption("root=ubi0:system"))) {
		return
	}
	profile := filepath.Join(configDir, "wpa.conf")
	if strings.Contains(read(profile), "network={") {
		return
	}
	for range 20 {
		if exists("/run/cmcc-bt/ready") {
			break
		}
		time.Sleep(500 * time.Millisecond)
	}
	radioMu.Lock()
	defer radioMu.Unlock()
	if cmccProvision.manual || strings.Contains(read(profile), "network={") {
		return
	}
	if err := openProvisioning(); err != nil {
		log.Printf("CMCC initial provisioning: %v", err)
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
func switchWifi(ssid, pass string) error {
	program := setupProgram
	viaAP := exists(setupReady)
	if viaAP {
		if _, err := command(15, program, "stop"); err != nil {
			return err
		}
	}
	playCMCCPrompt("net_connecting")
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

func startCMCCProvisioning() error {
	return setProvisioning(true)
}

func setProvisioning(enable bool) error {
	if !radioMu.TryLock() {
		return errors.New("radio busy")
	}
	defer radioMu.Unlock()
	cmccProvision.manual = true
	if !enable {
		return stopProvisioning()
	}
	return openProvisioning()
}

// Serialize AP transitions, scans and joins with radioMu. A timer that has
// already fired can still be waiting for the lock when another session opens.
func cancelProvisionTimeout() {
	if cmccProvision.deadline != nil {
		cmccProvision.deadline.Stop()
		cmccProvision.deadline = nil
	}
}

func stopProvisioning() error {
	stopCMCCImprov()
	if exists(setupReady) {
		if _, err := command(18, setupProgram, "stop"); err != nil {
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
		return startCMCCImprov()
	}
	if wlanSwitchPath() != "" {
		if err := setStationRadio(true); err != nil {
			return err
		}
	}
	networks, _ := scanWifi()
	_, apErr := command(15, setupProgram, "start")
	bleErr := startCMCCImprov()
	if apErr != nil && bleErr != nil {
		return errors.Join(apErr, bleErr)
	}
	// One deadline owns both transports, including BLE-only fallback.
	armProvisionTimeout(setupWindow)
	if apErr != nil {
		log.Printf("CMCC setup AP: %v", apErr)
		playCMCCPrompt("net_config_mode")
		return nil
	}
	if bleErr != nil {
		log.Printf("CMCC Improv BLE: %v", bleErr)
	}
	cmccProvision.Lock()
	cmccProvision.networks = networks
	cmccProvision.result = ""
	cmccProvision.joinID = ""
	cmccProvision.Unlock()
	playCMCCPrompt("net_config_mode")
	return nil
}

func armProvisionTimeout(delay time.Duration) {
	cancelProvisionTimeout()
	var timer *time.Timer
	timer = time.AfterFunc(delay, func() {
		radioMu.Lock()
		defer radioMu.Unlock()
		if cmccProvision.deadline == timer {
			if err := stopProvisioning(); err != nil {
				log.Printf("setup AP timeout: %v", err)
			}
		}
	})
	cmccProvision.deadline = timer
}

func serveCMCCProvision(w http.ResponseWriter, r *http.Request) {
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
	case (r.Method == "GET" || r.Method == "HEAD") && (r.URL.Path == "/" || r.URL.Path == "/provision.js" || r.URL.Path == "/wifi-result.js"):
		name := "provision.html"
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if r.URL.Path != "/" {
			name = strings.TrimPrefix(r.URL.Path, "/")
			w.Header().Set("Content-Type", "application/javascript")
		}
		page, _ := assets.ReadFile("assets/" + name)
		_, _ = w.Write(page)
	case r.Method == "GET" && r.URL.Path == "/setup-wifi":
		cmccProvision.Lock()
		defer cmccProvision.Unlock()
		reply(w, 200, map[string]any{"name": read(setupReady), "networks": cmccProvision.networks, "result": cmccProvision.result})
	case r.Method == "POST" && r.URL.Path == "/setup-wifi":
		joinCMCCProvision(w, r)
	case r.URL.Path == "/setup-result":
		serveSetupResult(w, r)
	case (r.Method == "GET" || r.Method == "HEAD") && !strings.HasPrefix(r.URL.Path, "/api/"):
		http.Redirect(w, r, "/", http.StatusFound)
	default:
		http.NotFound(w, r)
	}
}

func joinCMCCProvision(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("X-CMCC-Request") != "1" ||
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
	cmccProvision.Lock()
	cmccProvision.joinID = id
	cmccProvision.origin = "http://" + r.Host
	cmccProvision.expires = time.Now().Add(3 * time.Minute)
	cmccProvision.result, cmccProvision.ip = "joining", ""
	cmccProvision.Unlock()
	acceptRadioChange(w, map[string]any{"joining": true, "host": speakerLocalHost(), "id": id}, func() {
		err := switchWifi(ssid, password)
		cmccProvision.Lock()
		if err == nil {
			cmccProvision.result, cmccProvision.ip = "connected", stationIPv4()
		} else {
			cmccProvision.result = "failed"
		}
		cmccProvision.Unlock()
		if err != nil {
			playCMCCPrompt("net_failed")
		} else {
			stopCMCCImprov()
			playCMCCPrompt("net_connected")
		}
	})
}

// Only the page that submitted this join may read its result across origins.
func serveSetupResult(w http.ResponseWriter, r *http.Request) {
	cmccProvision.Lock()
	defer cmccProvision.Unlock()
	origin := r.Header.Get("Origin")
	if r.Method != http.MethodGet || cmccProvision.joinID == "" || r.URL.Query().Get("id") != cmccProvision.joinID ||
		!time.Now().Before(cmccProvision.expires) || (origin != "" && origin != cmccProvision.origin) {
		http.NotFound(w, r)
		return
	}
	if origin != "" {
		w.Header().Set("Access-Control-Allow-Origin", origin)
		w.Header().Set("Vary", "Origin")
	}
	reply(w, 200, map[string]string{"result": cmccProvision.result, "ip": cmccProvision.ip})
}
