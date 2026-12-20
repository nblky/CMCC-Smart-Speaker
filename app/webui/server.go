// SPDX-License-Identifier: GPL-2.0-only
// Device-side HTTP service for CMCC speakers.
package main

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"
)

const musicDir = "/run/cmcc-music"
const quota = 16 << 20

var validID = regexp.MustCompile("^[a-f0-9]{32}$")
var mediaMu, radioMu, authMu sync.Mutex
var sessions = map[string]time.Time{}
var failures int
var retryAfter time.Time

func boardValue(name, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return fallback
}

const miniModel = "CMCC-MINI S1I"

var model = os.Getenv("CMCC_MODEL")
var usbAddress = os.Getenv("CMCC_USB_IP")
var usbPeer = os.Getenv("CMCC_USB_PEER")
var listenAddress = boardValue("CMCC_WEB_ADDR", "0.0.0.0:80")

func randomID() string {
	var b [16]byte
	rand.Read(b[:])
	return hex.EncodeToString(b[:])
}
func read(path string) string { b, _ := os.ReadFile(path); return strings.TrimSpace(string(b)) }
func exists(path string) bool { _, err := os.Stat(path); return err == nil }
func command(seconds int, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(seconds)*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, name, args...).Output()
	return strings.TrimSpace(string(out)), err
}
func panel(cmd string) (json.RawMessage, error) {
	local := &net.UnixAddr{Name: "/run/cmcc-web/req-" + randomID(), Net: "unixgram"}
	defer os.Remove(local.Name)
	c, err := net.DialUnix("unixgram", local, &net.UnixAddr{Name: "/run/sl1-panel.sock", Net: "unixgram"})
	if err != nil {
		return nil, errors.New("panel offline")
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(2 * time.Second))
	if _, err = c.Write([]byte(cmd)); err != nil {
		return nil, err
	}
	b := make([]byte, 400)
	n, err := c.Read(b)
	if err != nil {
		return nil, err
	}
	var reply struct{ Error string }
	if err = json.Unmarshal(b[:n], &reply); err != nil {
		return nil, err
	}
	if reply.Error != "" {
		return nil, errors.New(reply.Error)
	}
	return json.RawMessage(b[:n]), nil
}

type song struct {
	Seconds   float64
	ID, Title string
	Bytes     int64
}

func library() ([]song, int64) {
	files, _ := filepath.Glob(musicDir + "/*.wav")
	tracks := []song{}
	var size int64
	for _, p := range files {
		i, err := os.Stat(p)
		if err != nil {
			continue
		}
		id := strings.TrimSuffix(filepath.Base(p), ".wav")
		size += i.Size()
		var rate uint32
		if f, err := os.Open(p); err == nil {
			var b [4]byte
			if _, err = f.ReadAt(b[:], 28); err == nil {
				rate = binary.LittleEndian.Uint32(b[:])
			}
			f.Close()
		}
		if rate > 0 {
			tracks = append(tracks, song{float64(i.Size()-44) / float64(rate), id, read(musicDir + "/" + id + ".title"), i.Size()})
		}
	}
	return tracks, size
}
func fields(data string) map[string]string {
	m := map[string]string{}
	for _, line := range strings.Split(data, "\n") {
		k, v, ok := strings.Cut(line, "=")
		if ok {
			m[k] = v
		}
	}
	return m
}
func sl1LEDChannels() [3]string {
	var channels [3]string
	for i, name := range []string{"red", "green", "blue"} {
		channels[i] = read("/sys/class/leds/" + name + "/brightness")
	}
	return channels
}

func sl1IndicatorRGB() [3]int {
	var rgb [3]int
	for i, value := range sl1LEDChannels() {
		rgb[i], _ = strconv.Atoi(value)
	}
	return rgb
}

func firmwareVersion() string {
	return read(boardValue("CMCC_RELEASE_FILE", "/etc/cmcc-release"))
}

func kernelRelease() string { return read("/proc/sys/kernel/osrelease") }

func kernelDescription() string {
	release := kernelRelease()
	if release == "" {
		return "Linux (osrelease unavailable)"
	}
	return strings.TrimSpace("Linux " + release + " " + read("/proc/sys/kernel/version"))
}

func state() map[string]any {
	kernel := kernelDescription()
	usbIP := ""
	if iface, err := net.InterfaceByName("usb0"); err == nil {
		addrs, _ := iface.Addrs()
		for _, addr := range addrs {
			ip, _, err := net.ParseCIDR(addr.String())
			if err == nil && ip.To4() != nil {
				usbIP = ip.String()
				break
			}
		}
	}
	w, _ := wpa("STATUS")
	wifi := fields(w)
	p, _ := panel("state")
	bt, _ := command(2, "hciconfig", "hci0")
	led := sl1LEDChannels()
	info := strings.Fields(read("/proc/uptime"))
	up := 0.
	if len(info) > 0 {
		up, _ = strconv.ParseFloat(info[0], 64)
	}
	var free int
	for _, line := range strings.Split(read("/proc/meminfo"), "\n") {
		if strings.HasPrefix(line, "MemAvailable:") {
			fmt.Sscanf(line, "MemAvailable: %d", &free)
		}
	}
	mediaMu.Lock()
	tracks, used := library()
	mediaMu.Unlock()
	var rgb []int
	var audio *cmccAudioState
	var speakerEQ *s1SpeakerTuning
	if usesSharedVolume() {
		value, _ := cmccSnapshot()
		audio = &value
	}
	if model == "CMCC-S1" {
		speakerEQ = currentS1EQ()
	}
	if sharedLightBoard() {
		rgb = ringColor()
	}
	var ringLights any
	if sharedLightBoard() {
		ringLights = speakerRingFrame()
	}
	if model == "CMCC-SL1" {
		// Existing backup clients also consume the legacy panel.rgb field.
		var state map[string]any
		if json.Unmarshal(p, &state) == nil && state != nil {
			state["rgb"] = rgb
			p, _ = json.Marshal(state)
		}
	}
	aec := exists("/opt/sl1-voice/bin/sl1-aec")
	calibrated := exists("/run/sl1-cal/front") && exists("/run/sl1-cal/right")
	if model == miniModel || model == "CMCC-S1" {
		cmccArray.Lock()
		aec = cmccArray.referenceReady && time.Since(cmccArray.last) < time.Second
		calibrated = validCMCCOrientation(cmccArray.profile.Orientation)
		cmccArray.Unlock()
	}
	return map[string]any{"model": model, "alarms": speakerClock.view(time.Now()), "version": firmwareVersion(), "release": "CMCC Speaker OS " + firmwareVersion(), "profile": read("/etc/cmcc-profile"), "kernel": kernel, "usbIP": usbIP, "usbAuto": rustMixer || loginSettings().Scope == "wifi", "uptime": int(up), "freeKiB": free,
		"setupAP": read(setupReady), "setupBLE": cmccImprov.advertising.Load(), "music": currentMusic(),
		"panel": p, "mic": microphoneStatus(), "media": mediaStatus(), "led": led, "ssid": wifi["ssid"], "wifi": wifi["wpa_state"], "ip": wifi["ip_address"], "bt": exists("/sys/class/bluetooth/hci0"), "btUp": strings.Contains(bt, "UP RUNNING"), "btControl": bt != "", "btPair": pairStatus(), "btSink": exists("/run/cmcc-bt/ready"),
		"ivw": exists("/opt/sl1-voice/ivw/mini2.jet"), "aec": aec, "calibrated": calibrated,
		"ringLights": ringLights, "songs": tracks, "used": used, "quota": quota, "settingsPersistent": configDir != runtimeDir, "ringRGB": rgb, "audio": audio, "speakerEQ": speakerEQ, "userEQ": currentUserEQ()}
}
func upload(r *http.Request) error {
	mediaMu.Lock()
	defer mediaMu.Unlock()
	_, size := library()
	budget := int64(quota) - size
	title := strings.TrimSpace(r.URL.Query().Get("title"))
	if title == "" || len(title) > 200 {
		return errors.New("invalid title")
	}
	if r.ContentLength > budget || budget < 48 {
		return errors.New("library full")
	}
	var h [44]byte
	if _, err := io.ReadFull(r.Body, h[:]); err != nil {
		return err
	}
	u := binary.LittleEndian
	n := int64(u.Uint32(h[40:44]))
	rate := u.Uint32(h[24:28])
	channels := u.Uint16(h[22:24])
	block := channels * 2
	format := (rate == 44100 && channels == 2) || (rate == 22050 && channels == 1)
	if string(h[:4]) != "RIFF" || string(h[8:16]) != "WAVEfmt " || u.Uint32(h[16:20]) != 16 || u.Uint16(h[20:22]) != 1 || !format || u.Uint32(h[28:32]) != rate*uint32(block) || u.Uint16(h[32:34]) != block || u.Uint16(h[34:36]) != 16 || string(h[36:40]) != "data" || n < 2 || n%int64(block) != 0 || n+44 > budget || int64(u.Uint32(h[4:8])) != 36+n {
		return errors.New("invalid WAV or library full")
	}
	id := randomID()
	base := musicDir + "/" + id
	f, err := os.CreateTemp(musicDir, ".upload-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if _, err = f.Write(h[:]); err != nil {
		return err
	}
	count, err := io.Copy(f, io.LimitReader(r.Body, n+1))
	if err != nil || count != n {
		return errors.New("incomplete upload")
	}
	if err = f.Close(); err != nil {
		return err
	}
	if err = os.WriteFile(base+".title", []byte(title), 0600); err != nil {
		return err
	}
	if err = os.Rename(f.Name(), base+".wav"); err != nil {
		os.Remove(base + ".title")
	}
	return err
}

type input struct {
	Words              []s1WakeWord
	Value              *int
	RGB                []int
	ID, Password, Name string
}

func reply(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}
func fail(w http.ResponseWriter, status int, msg string) {
	reply(w, status, map[string]string{"error": msg})
}
func usbClient(r *http.Request) bool {
	addr := r.Context().Value(http.LocalAddrContextKey).(net.Addr).(*net.TCPAddr)
	peer, _, err := net.SplitHostPort(r.RemoteAddr)
	return err == nil && addr.IP.Equal(net.ParseIP(usbAddress)) && peer == usbPeer
}

// Speaker OS has one management session for all pages and API routes.
func reportAccess(r *http.Request) bool {
	return session(r) && (rustMixer || usbClient(r) || loginSettings().Scope != "off")
}
func session(r *http.Request) bool {
	authMu.Lock()
	defer authMu.Unlock()
	return sessionLocked(r)
}
func sessionLocked(r *http.Request) bool {
	if webAuth.Scope == "off" || (webAuth.Scope == "wifi" || rustMixer) && usbClient(r) {
		return true
	}
	c, err := r.Cookie("cmcc")
	return err == nil && time.Now().Before(sessions[c.Value])
}
func login(w http.ResponseWriter, password string) {
	authMu.Lock()
	defer authMu.Unlock()
	if time.Now().Before(retryAfter) {
		fail(w, 429, "try again later")
		return
	}
	expected := []byte(webAuth.Password)
	ok := len(expected) > 0 && subtle.ConstantTimeCompare([]byte(password), expected) == 1
	if webAuth.PINHash != "" {
		ok = validPIN(password) && bcrypt.CompareHashAndPassword([]byte(webAuth.PINHash), []byte(password)) == nil
	}
	if !ok {
		failures++
		if failures >= 6 {
			retryAfter = time.Now().Add(30 * time.Second)
			failures = 0
		}
		fail(w, 401, "incorrect password")
		return
	}
	failures = 0
	for k, end := range sessions {
		if time.Now().After(end) {
			delete(sessions, k)
		}
	}
	if len(sessions) >= 64 {
		for k := range sessions {
			delete(sessions, k)
			break
		}
	}
	key := randomID()
	sessions[key] = time.Now().Add(12 * time.Hour)
	http.SetCookie(w, &http.Cookie{Name: "cmcc", Value: key, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode, MaxAge: 43200})
	reply(w, 200, true)
}
func scanWifi() ([]map[string]any, error) {
	monitor, err := openWPA()
	if err != nil {
		return nil, err
	}
	defer os.Remove(monitor.LocalAddr().String())
	defer monitor.Close()
	monitor.SetDeadline(time.Now().Add(2 * time.Second))
	if _, err := monitor.Write([]byte("ATTACH")); err != nil {
		return nil, err
	}
	var event [1024]byte
	n, err := monitor.Read(event[:])
	if err != nil || strings.TrimSpace(string(event[:n])) != "OK" {
		return nil, errors.New("cannot monitor Wi-Fi scans")
	}
	defer func() {
		monitor.SetWriteDeadline(time.Now().Add(200 * time.Millisecond))
		monitor.Write([]byte("DETACH"))
	}()
	r, err := command(2, "wpa_cli", "-p", "/run/wpa_supplicant", "-i", "wlan0", "scan", "TYPE=ONLY")
	if err != nil || (r != "OK" && r != "FAIL-BUSY") {
		return nil, errors.New("scan unavailable")
	}
	monitor.SetReadDeadline(time.Now().Add(12 * time.Second))
	for {
		n, err := monitor.Read(event[:])
		if err != nil {
			return nil, errors.New("Wi-Fi scan did not finish")
		}
		_, message, _ := strings.Cut(string(event[:n]), ">")
		if strings.HasPrefix(message, "CTRL-EVENT-SCAN-FAILED") {
			return nil, errors.New("Wi-Fi driver could not complete the scan")
		}
		if strings.HasPrefix(message, "CTRL-EVENT-SCAN-RESULTS") {
			break
		}
	}
	r, err = command(2, "wpa_cli", "-p", "/run/wpa_supplicant", "-i", "wlan0", "scan_results")
	if err != nil {
		return nil, err
	}
	rows := []map[string]any{}
	seen := map[string]bool{}
	for _, line := range strings.Split(r, "\n") {
		x := strings.SplitN(line, "\t", 5)
		if len(x) == 5 && btAddress.MatchString(x[0]) && x[4] != "" && !seen[x[4]] {
			security := "unknown"
			if strings.Contains(x[3], "WPA2-PSK") {
				security = "wpa2"
			} else if !strings.Contains(x[3], "WPA") && !strings.Contains(x[3], "WEP") {
				security = "open"
			}
			band := "2.4"
			if freq, _ := strconv.Atoi(x[1]); freq >= 5000 {
				band = "5"
			}
			signal, _ := strconv.Atoi(x[2])
			rows = append(rows, map[string]any{"ssid": x[4], "signal": signal, "bands": band, "security": security})
			seen[x[4]] = true
		}
	}
	return rows, nil
}
func serve(w http.ResponseWriter, r *http.Request) {
	if sharedLightBoard() && setupClient(r) {
		serveCMCCProvision(w, r)
		return
	}
	host := r.Host
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	local := r.Context().Value(http.LocalAddrContextKey).(net.Addr).(*net.TCPAddr)
	if host == "" || (!local.IP.Equal(net.ParseIP(host)) && !strings.EqualFold(host, speakerLocalHost())) {
		fail(w, 403, "use the device IP address")
		return
	}
	if sharedSecurityBoard() && cmccWebScope() == "usb" && !usbClient(r) {
		fail(w, 403, "Web access is limited to USB")
		return
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; object-src 'none'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'"+setupConnectPolicy())
	if storageUnavailable && !usbClient(r) {
		fail(w, 503, "settings storage unavailable; use USB")
		return
	}
	if r.URL.Path == "/setup-result" && sharedLightBoard() {
		serveSetupResult(w, r)
		return
	}
	if rustMixer && serveRemote(w, r) {
		return
	}
	if serveDashboard(w, r) {
		return
	}
	if !strings.HasPrefix(r.URL.Path, "/api/") {
		http.NotFound(w, r)
		return
	}
	action := strings.TrimPrefix(r.URL.Path, "/api/")
	if action == "session" && r.Method == "GET" {
		cfg := loginSettings()
		scope := cfg.Scope
		if rustMixer && scope == "all" {
			scope = "wifi"
		}
		bypass := scope == "off" || (scope == "wifi" && usbClient(r))
		kind := "password"
		if _, e := strconv.ParseUint(cfg.Password, 10, 64); e == nil || cfg.PINHash != "" {
			kind = "pin"
		}
		listen := "all"
		manageLogin := session(r)
		if sharedSecurityBoard() {
			listen = cmccWebScope()
			manageLogin = manageLogin && !storageUnavailable && configDir != runtimeDir
		}
		reply(w, 200, map[string]any{"reports": reportAccess(r), "admin": session(r), "need_login": !bypass, "logged_in": session(r) && !bypass, "auth": scope, "auth_kind": kind, "done": true, "listen": listen, "manageLogin": manageLogin})
		return
	}
	if action == "security" && r.Method == "GET" && sharedSecurityBoard() {
		cmccSecurity(w, r)
		return
	}
	if action == "preview" && r.Method == "GET" && session(r) {
		path := r.URL.Query().Get("path")
		if path != "" {
			if data, e := deviceFile(path); e == nil {
				w.Header().Set("Content-Type", "text/plain; charset=utf-8")
				_, _ = io.WriteString(w, data.(string))
				return
			}
		}
		http.NotFound(w, r)
		return
	}
	if action == "voice" && r.Method == "GET" && (sharedVoiceBoard() || model == miniModel) {
		if !session(r) {
			fail(w, 401, "login required")
			return
		}
		reply(w, 200, cmccVoiceStatus())
		return
	}
	if action == "integrations" && r.Method == "GET" && sharedVoiceBoard() {
		if !session(r) {
			fail(w, 401, "login required")
			return
		}
		reply(w, 200, cmccIntegrations())
		return
	}
	if action == "sound-settings" && r.Method == "GET" && sharedSoundBoard() {
		if !session(r) {
			fail(w, 401, "login required")
			return
		}
		reply(w, 200, cmccSoundPreferences())
		return
	}
	if strings.HasPrefix(action, "firmware-") && !supportedModel() {
		fail(w, 409, "unknown speaker model")
		return
	}
	if action == "firmware-status" && r.Method == "GET" {
		if !session(r) {
			fail(w, 401, "login required")
			return
		}
		switch model {
		case "CMCC-SL1":
			reply(w, 200, sl1ABStatus())
		case miniModel:
			reply(w, 200, miniS1FirmwareStatus())
		case "CMCC-S1":
			reply(w, 200, s1FirmwareStatus())
		}
		return
	}
	if r.Method == "GET" && sharedLightBoard() && (action == "ring-settings" || action == "ring-frame") {
		if !session(r) {
			fail(w, 401, "login required")
			return
		}
		if action == "ring-settings" {
			reply(w, 200, cmccRingPreferences())
		} else {
			reply(w, 200, speakerRingFrame())
		}
		return
	}
	if action == "state" && r.Method == "GET" {
		if !session(r) {
			fail(w, 401, "login required")
			return
		}
		reply(w, 200, state())
		return
	}
	if r.Method != "POST" {
		fail(w, 405, "POST required")
		return
	}
	if r.Header.Get("X-CMCC-Request") != "1" || (r.Header.Get("Origin") != "" && r.Header.Get("Origin") != "http://"+r.Host) {
		fail(w, 403, "invalid origin")
		return
	}
	if action != "login" && !session(r) {
		fail(w, 401, "login required")
		return
	}
	if action == "alarms" {
		serveAlarms(w, r)
		return
	}
	if action == "diagnostics" || action == "diagnostics-save" {
		if !reportAccess(r) {
			fail(w, 403, "sign in with a Web password or connect via USB")
			return
		}
		if !reportMu.TryLock() {
			fail(w, 409, "diagnostics busy")
			return
		}
		defer reportMu.Unlock()
		if action == "diagnostics-save" {
			if err := saveReport(manualReport, "manual"); err != nil {
				fail(w, 409, err.Error())
				return
			}
			reply(w, 200, true)
			return
		}
		w.Header().Set("Content-Disposition", `attachment; filename="cmcc-diagnostics.txt"`)
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = io.WriteString(w, exportReport())
		return
	}
	if name, ok := strings.CutPrefix(action, "music/"); ok {
		serveMusic(w, r, name)
		return
	}
	if action == "security" && sharedSecurityBoard() {
		cmccSecurity(w, r)
		return
	}
	if model == "CMCC-SL1" && (action == "firmware-stage" || action == "firmware-install") {
		sl1Firmware(w, r, action == "firmware-install")
		return
	}
	if action == "firmware-recovery" {
		s1MigrateRecovery(w, r)
		return
	}
	if action == "firmware-stage" {
		if model == miniModel {
			verifyMiniS1Firmware(w, r)
			return
		}
		s1StageUpgrade(w, r)
		return
	}
	if action == "firmware-install" {
		cmccConfirmUpgrade(w, r)
		return
	}
	if action == "firmware-check" {
		checkS1FirmwareUpload(w, r)
		return
	}
	if action == "upload" {
		if r.Header.Get("Content-Type") != "application/octet-stream" {
			fail(w, 415, "binary WAV required")
			return
		}
		if err := upload(r); err != nil {
			fail(w, 400, err.Error())
			return
		}
		reply(w, 201, true)
		return
	}
	var in input
	if r.Header.Get("Content-Type") != "application/json" {
		fail(w, 415, "JSON required")
		return
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
	if action == "voice-restore-calibration" {
		if model != "CMCC-S1" || !rustMixer {
			fail(w, 404, "calibration restore unavailable")
			return
		}
		profile, replace, err := decodeS1Calibration(decoder)
		if err != nil {
			fail(w, 400, err.Error())
			return
		}
		if err := restoreS1Calibration(profile, replace); err != nil {
			fail(w, 409, err.Error())
			return
		}
		reply(w, 200, true)
		return
	}
	if err := decoder.Decode(&in); err != nil {
		fail(w, 400, "invalid JSON")
		return
	}
	var result any = true
	var err error
	switch action {
	case "key-sample":
		if model != "CMCC-S1" || !rustMixer || !reportAccess(r) {
			fail(w, 404, "key ADC unavailable")
			return
		}
		result, err = sampleS1Keys(r.Context())
	case "login":
		login(w, in.Password)
		return
	case "logout":
		c, _ := r.Cookie("cmcc")
		authMu.Lock()
		if c != nil {
			delete(sessions, c.Value)
		}
		authMu.Unlock()
	case "set-auth", "usb-auto", "password":
		if sharedSecurityBoard() && (storageUnavailable || configDir == runtimeDir) {
			fail(w, 503, "persistent settings storage unavailable")
			return
		}
		authMu.Lock()
		defer authMu.Unlock()
		if rustMixer {
			// Check the session again under the commit lock: another client
			// may have enabled a PIN while this request was being decoded.
			if !sessionLocked(r) {
				fail(w, 401, "login required")
				return
			}
			if action != "set-auth" || (in.Name != "off" && in.Name != "wifi") || (in.Name == "off" && in.Password != "") || (in.Name == "wifi" && !validPIN(in.Password)) {
				fail(w, 400, "use a 6-12 digit Wi-Fi PIN or disable login")
				return
			}
			cfg := loginConfig{Scope: in.Name}
			if cfg.Scope == "wifi" {
				hash, e := bcrypt.GenerateFromPassword([]byte(in.Password), bcrypt.DefaultCost)
				if e != nil {
					fail(w, 500, "cannot protect PIN")
					return
				}
				cfg.PINHash = string(hash)
			}
			err = setLogin(cfg)
			if err == nil {
				failures = 0
				retryAfter = time.Time{}
			}
			break
		}
		cfg := webAuth
		switch action {
		case "set-auth":
			cfg.Scope = in.Name
			if cfg.Scope == "off" {
				cfg.Password = ""
			} else if in.Password != "" {
				cfg.Password = in.Password
			}
		case "password":
			cfg.Password = in.Password
			if cfg.Scope == "off" {
				cfg.Scope = "all"
			}
		case "usb-auto":
			if in.Value == nil || (*in.Value != 0 && *in.Value != 1) {
				fail(w, 400, "invalid login setting")
				return
			}
			cfg.Scope = "all"
			if *in.Value == 1 {
				cfg.Scope = "wifi"
			}
		}
		if in.Password != "" && len(in.Password) < 6 {
			fail(w, 400, "use 6–100 bytes")
			return
		}
		err = setLogin(cfg)
	case "voice-local":
		if model != "CMCC-S1" || !rustMixer {
			fail(w, 404, "local commands unavailable")
			return
		}
		err = setS1Local(in.Value)
	case "voice-wake":
		if model != "CMCC-S1" || !exists(s1ModelDir+"base.txt") || !exists("/usr/bin/cmcc-kws") {
			fail(w, 404, "wake settings unavailable")
			return
		}
		err = setS1Wake(in.Words)
	case "voice-calibrate", "voice-orient", "voice-orient-reset", "voice-cover":
		if !sharedVoiceBoard() && model != miniModel {
			fail(w, 404, "microphone array is unavailable")
			return
		}
		if !measurementMu.TryLock() {
			fail(w, 409, "measurement already running")
			return
		}
		defer measurementMu.Unlock()
		if action == "voice-cover" {
			if model != "CMCC-S1" || !rustMixer || in.Value == nil {
				fail(w, 400, "invalid S1 cover step")
				return
			}
			result, err = s1CoverStep(r.Context(), in.ID, *in.Value)
		} else if action == "voice-orient-reset" {
			if model != "CMCC-S1" {
				fail(w, 404, "unsupported board")
				return
			}
			err = resetS1Orientation()
		} else if action == "voice-calibrate" {
			err = calibrateCMCCRoom()
		} else if in.Value != nil {
			err = calibrateCMCCOrientation(*in.Value)
		} else {
			err = errors.New("missing microphone position")
		}
	case "sound-settings":
		if !sharedSoundBoard() {
			fail(w, 404, "sound settings unavailable")
			return
		}
		if in.Value == nil || (*in.Value != 0 && *in.Value != 1) {
			fail(w, 400, "invalid sound setting")
			return
		}
		switch in.ID {
		case "operation_sounds", "startup_chime", "wake_chime":
		default:
			fail(w, 400, "invalid sound setting")
			return
		}
		err = setCMCCSound(in.ID, *in.Value == 1)
		result = cmccSoundPreferences()
	case "reboot":
		if migrationBusy() {
			fail(w, 409, "Recovery operation busy")
			return
		}
		if !sharedVoiceBoard() {
			fail(w, 404, "reboot unavailable")
			return
		}
		queueCMCCReboot()
		reply(w, 202, true)
		return
	case "volume", "volume-percent", "mic", "media-mute", "pause", "seek":
		if in.Value == nil {
			fail(w, 400, "value required")
			return
		}
		if (usesSharedVolume() && (action == "volume" || action == "volume-percent" || action == "media-mute")) ||
			((model == "CMCC-S1" || model == miniModel) && action == "mic") {
			if action == "mic" && *in.Value == 2 {
				fail(w, 400, "expected 0 or 1")
				return
			}
			err = changeCMCCAudio(action, *in.Value, nil, volumeOrigin{name: "web"})
		} else if action == "volume-percent" {
			result, err = panel(fmt.Sprintf("volume-percent %d", *in.Value))
		} else {
			result, err = panel(fmt.Sprintf("%s %d", action, *in.Value))
		}
	case "rgb":
		if len(in.RGB) != 3 {
			fail(w, 400, "RGB required")
			return
		}
		if sharedLightBoard() {
			err = setRingColor(in.RGB)
		} else {
			result, err = panel(fmt.Sprintf("rgb %d %d %d", in.RGB[0], in.RGB[1], in.RGB[2]))
		}
	case "set-ring":
		if !sharedLightBoard() {
			fail(w, 404, "light ring settings unavailable")
			return
		}
		err = setCMCCRingSetting(in.ID, in.Name)
	case "set-integration":
		if !sharedVoiceBoard() {
			fail(w, 404, "integration controls unavailable")
			return
		}
		err = setCMCCIntegration(in.ID, in.Value)
	case "play", "remove":
		if !validID.MatchString(in.ID) {
			fail(w, 400, "invalid track")
			return
		}
		mediaMu.Lock()
		if action == "play" {
			result, err = panel("play " + in.ID)
		} else {
			err = os.Remove(musicDir + "/" + in.ID + ".wav")
			if err == nil {
				os.Remove(musicDir + "/" + in.ID + ".title")
			}
		}
		mediaMu.Unlock()
	case "stop":
		result, err = panel("stop")
	case "file":
		result, err = deviceFile(in.Name)
	case "bt-pair":
		err = openPairWindow()
	case "bt-pair-stop":
		stopPairWindow()
	case "bt-answer":
		err = answerPair(in)
	case "user-eq":
		result, err = setUserEQ(in.Name, in.ID, in.Value)
	case "speaker-eq":
		if userEQReady {
			fail(w, 409, "use user-eq for the ten-band equalizer")
			return
		}
		if in.Value == nil {
			fail(w, 400, "EQ gain required")
			return
		}
		if model == "CMCC-S1" {
			result, err = setS1EQ(in.Name, *in.Value)
			break
		}
		err = setSpeakerBand(in.Name, *in.Value)
		if err == nil {
			result, err = panel("state")
		}
	case "receiver-settings":
		result = receiverSettings()
	case "set-receiver":
		err = setReceiverOption(in.ID, in.Name)
	case "remote-playback":
		method := in.ID
		if method == "" && in.Value != nil {
			switch *in.Value {
			case 0:
				method = "Pause"
			case 1:
				method = "Play"
			}
		}
		switch method {
		case "Play", "Pause", "Next", "Previous", "Stop":
			err = remotePlayback(in.Name, method)
			switch in.Name {
			case "airplay", "dlna", "bluetooth":
				s1TracePlayback("web", in.Name, map[string]byte{"Pause": 'P', "Play": 'R', "Stop": 'S', "Next": 'N', "Previous": 'A'}[method], err)
			}
		default:
			fail(w, 400, "invalid playback command")
			return
		}
	case "dlna-service":
		if in.Value == nil || (*in.Value != 0 && *in.Value != 1) {
			fail(w, 400, "expected 0 or 1")
			return
		}
		op := "off"
		if *in.Value == 1 {
			op = "on"
		}
		err = setReceiverOption("dlna.enabled", op)
	case "telemetry":
		result = telemetry()
	case "directory":
		result = diagnosticDirectory(strings.TrimRight(in.Name, "/") + "/")
	case "bt-devices":
		result, err = pairedPhones()
	case "bt-forget":
		err = forgetPhone(in.ID)
	case "bt-info":
		result = bluetoothDetail()
	case "station":
		result = stationDetails()
	case "wifi-radio", "wifi-forget":
		if action == "wifi-radio" && (in.Value == nil || (*in.Value != 0 && *in.Value != 1)) {
			fail(w, 400, "invalid radio state")
			return
		}
		if !radioMu.TryLock() {
			fail(w, 409, "radio busy")
			return
		}
		var change func() error
		if action == "wifi-radio" {
			change = func() error { return setStationRadio(*in.Value == 1) }
		} else {
			id, name := stationProfile()
			if id == "" || in.Name != name {
				radioMu.Unlock()
				fail(w, 409, "wireless profile changed")
				return
			}
			change = func() error { return forgetWifi(id) }
		}
		if !usbClient(r) && (action == "wifi-forget" || *in.Value == 0) {
			acceptRadioChange(w, map[string]bool{"disconnecting": true}, func() {
				if err := change(); err != nil {
					log.Printf("%s: %v", action, err)
				}
			})
			return
		}
		defer radioMu.Unlock()
		err = change()
	case "link":
		result = radioState()
	case "diag":
		result, err = diagnostics(in.Name)
	case "bt-name":
		if !validName(in.Name) {
			fail(w, 400, "invalid controller name")
			return
		}
		if !radioMu.TryLock() {
			fail(w, 409, "radio busy")
			return
		}
		defer radioMu.Unlock()
		err = setBluetoothName(in.Name)
	case "wifi-provision":
		if !sharedLightBoard() {
			fail(w, 404, "provisioning unavailable")
			return
		}
		if in.Value != nil && *in.Value != 0 && *in.Value != 1 {
			fail(w, 400, "expected 0 or 1")
			return
		}
		// Older clients post an empty object to open setup.
		enable := in.Value == nil || *in.Value == 1
		if enable && !usbClient(r) && model != "CMCC-SL1" {
			if !radioMu.TryLock() {
				fail(w, 409, "radio busy")
				return
			}
			cmccProvision.manual = true
			// hostapd takes over wlan0, so acknowledge before dropping this connection.
			acceptRadioChange(w, map[string]bool{"starting": true}, func() {
				if err := openProvisioning(); err != nil {
					log.Printf("start provisioning: %v", err)
				}
			})
			return
		}
		err = setProvisioning(enable)
	case "wifi-join":
		if err = checkProfile(in.Name, in.Password); err != nil {
			fail(w, 400, err.Error())
			return
		}
		if !radioMu.TryLock() {
			fail(w, 409, "radio busy")
			return
		}
		cmccProvision.manual = true
		if !usbClient(r) {
			acceptWifiJoin(w, r, in.Name, in.Password)
			return
		}
		defer radioMu.Unlock()
		err = switchWifi(in.Name, in.Password)
		if err == nil {
			result = map[string]string{"ip": stationIPv4()}
			stopCMCCImprov()
			playCMCCPrompt("net_connected")
		} else {
			playCMCCPrompt("net_failed")
		}
	case "wifi-scan", "wifi-networks":
		if !radioMu.TryLock() {
			fail(w, 409, "radio busy")
			return
		}
		defer radioMu.Unlock()
		if sharedLightBoard() && !setupClient(r) {
			cmccProvision.manual = true
			// S1 and MINI S1I share wlan0 with hostapd. SL1 has a separate ap0.
			if model != "CMCC-SL1" && exists(setupReady) {
				if err = stopProvisioning(); err != nil {
					fail(w, 409, err.Error())
					return
				}
			}
		}
		var networks []map[string]any
		networks, err = scanWifi()
		result = networks
		if action == "wifi-scan" {
			labels := []string{}
			for _, v := range networks {
				labels = append(labels, fmt.Sprintf("%s  ·  %v dBm", v["ssid"], v["signal"]))
			}
			result = labels
		}
	case "bt-power":
		if in.Value == nil || (*in.Value != 0 && *in.Value != 1) {
			fail(w, 400, "invalid power")
			return
		}
		err = setBluetoothPower(*in.Value == 1)
	case "bt-scan":
		if !radioMu.TryLock() {
			fail(w, 409, "radio busy")
			return
		}
		defer radioMu.Unlock()
		// hcitool's classic inquiry terminates after a bounded scan.
		var output string
		output, err = command(15, "hcitool", "-i", "hci0", "scan", "--length=3", "--flush")
		rows := []string{}
		for _, line := range strings.Split(output, "\n") {
			if line = strings.TrimSpace(line); line != "" && !strings.HasPrefix(line, "Scanning") {
				rows = append(rows, line)
			}
		}
		result = rows
	default:
		fail(w, 404, "unknown action")
		return
	}
	if err != nil {
		fail(w, 409, err.Error())
		return
	}
	reply(w, 200, result)
}
func sharedVoiceBoard() bool { return model == "CMCC-S1" || model == "CMCC-SL1" }
func supportedModel() bool   { return sharedVoiceBoard() || model == miniModel }
func sharedLightBoard() bool { return supportedModel() }

func sharedSoundBoard() bool { return supportedModel() }

func usesSharedVolume() bool {
	return model == "CMCC-S1" || (model == miniModel && exists(boardValue("CMCC_PLAYBACK_NODE", "/dev/snd/pcmC0D0p")))
}

func main() {
	if len(os.Args) >= 2 && os.Args[1] == "service" {
		if err := serviceCommand(os.Args[2:]); err != nil {
			log.Fatal(err)
		}
		return
	}
	if len(os.Args) == 3 && os.Args[1] == "diagnostics" {
		if err := diagnosticCommand(os.Args[2]); err != nil {
			log.Fatal(err)
		}
		return
	}
	if filepath.Base(os.Args[0]) == "tr-volume" {
		if err := cmccAudioClient(os.Args[1:]); err != nil {
			log.Fatal(err)
		}
		return
	}
	if !supportedModel() || net.ParseIP(usbAddress) == nil || net.ParseIP(usbPeer) == nil {
		log.Fatal("missing or invalid board configuration in /etc/default/cmcc-web")
	}
	for _, path := range []string{runtimeDir, musicDir} {
		if err := os.MkdirAll(path, 0700); err != nil {
			log.Fatal(err)
		}
	}
	if exists(settingsReady) {
		configDir = settingsMount
	} else if exists("/etc/cmcc/persist-settings") {
		storageUnavailable = true
	}
	if len(os.Args) == 2 && os.Args[1] == "load-sounds" {
		loadCMCCSoundSettings()
		return
	}
	if rustMixer {
		// Speaker OS on the 256 MiB S1 only. The Go heap target is soft.
		// Keep these limits local to this process, including on gateway restart.
		runtime.GOMAXPROCS(2)
		debug.SetMemoryLimit(10 << 20)
	}
	if !storageUnavailable {
		if err := os.Symlink(configDir, receiverDir); err != nil && !os.IsExist(err) {
			log.Fatal(err)
		}
	}
	var err error
	webAuth, err = loadLogin(configDir)
	if err != nil {
		log.Fatal(err)
	}
	loadUserEQ()
	if sharedVoiceBoard() {
		go serveHousehold()
	}
	if model == "CMCC-S1" {
		loadS1EQ()
		startCMCCAudio()
	} else if model == "CMCC-SL1" {
		loadCMCCRing()
		go followSpeakerLights()
		go followCMCCReceiverPlayback()
		loadCMCCSoundSettings()
		go listenCMCCHABoard()
		go listenSpeakerKeys()
		go confirmSL1Trial()
		go listenCMCCArray()
		go publishCMCCHABoard()
		go provisionCMCCAtBoot()
	} else if model == miniModel {
		loadCMCCRing()
		if usesSharedVolume() {
			loadSharedVolume()
			loadCMCCSoundSettings()
			startCMCCPrompts("/usr/share/cmcc-mini-s1/sounds")
			muteMiniWake(cmccAudio.MicMuted)
			go listenCMCCArray()
			go followMiniWake()
			go listenCMCCVolume()
			go followCMCCAirPlayVolume()
			go followCMCCBluetoothConnections()
			go followCMCCBluetoothVolume()
		}
		go provisionCMCCAtBoot()
		go followSpeakerLights()
		go followCMCCReceiverPlayback()
		go listenSpeakerKeys()
	}

	if model == "CMCC-SL1" && userEQ.Initial > 0 {
		if _, err := panel(fmt.Sprintf("volume-percent %d", userEQ.Initial)); err != nil {
			log.Printf("initial volume: %v", err)
		}
	}
	speakerClock.start()
	s := http.Server{Addr: listenAddress, Handler: http.HandlerFunc(serve), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 3 * time.Minute, WriteTimeout: 3 * time.Minute, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 8192}
	go limitServiceLogs()
	log.Fatal(s.ListenAndServe())
}
