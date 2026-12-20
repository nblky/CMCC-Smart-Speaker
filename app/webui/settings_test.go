// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMain(m *testing.M) {
	// The installed service receives these values from the board overlay.
	model, usbAddress, usbPeer = "CMCC-SL1", "192.0.2.11", "192.0.2.12"
	os.Exit(m.Run())
}

func TestFirmwareRejectsUnknownModel(t *testing.T) {
	old := model
	t.Cleanup(func() { model = old })
	for _, model = range []string{"", "unknown"} {
		for _, action := range []string{"status", "check", "stage", "install"} {
			method := http.MethodPost
			if action == "status" {
				method = http.MethodGet
			}
			r := httptest.NewRequest(method, "http://"+usbAddress+"/api/firmware-"+action, nil)
			r = r.WithContext(context.WithValue(r.Context(), http.LocalAddrContextKey, &net.TCPAddr{IP: net.ParseIP(usbAddress), Port: 80}))
			r.Header.Set("X-CMCC-Request", "1")
			w := httptest.NewRecorder()
			serve(w, r)
			if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "unknown speaker model") {
				t.Fatalf("model=%q %s: %d %s", model, action, w.Code, w.Body.String())
			}
		}
	}
}

func TestFactoryLoginLifecycle(t *testing.T) {
	dir := t.TempDir()
	oldDir, oldAuth := configDir, webAuth
	configDir, webAuth = dir, loginConfig{Scope: "off"}
	t.Cleanup(func() { configDir, webAuth = oldDir, oldAuth })
	request := func(action, body, cookie string) *httptest.ResponseRecorder {
		method := "GET"
		if body != "" {
			method = "POST"
		}
		localIP := "192.168.1.4"
		if action == "set-auth" {
			localIP = usbAddress
		}
		r := httptest.NewRequest(method, "http://"+localIP+"/api/"+action, strings.NewReader(body))
		if action == "set-auth" {
			r.RemoteAddr = net.JoinHostPort(usbPeer, "32000")
		}
		r.Header.Set("X-CMCC-Request", "1")
		r.Header.Set("Content-Type", "application/json")
		if cookie != "" {
			r.Header.Set("Cookie", cookie)
		}
		r = r.WithContext(context.WithValue(r.Context(), http.LocalAddrContextKey, &net.TCPAddr{IP: net.ParseIP(localIP), Port: 80}))
		w := httptest.NewRecorder()
		serve(w, r)
		return w
	}
	check := func(w *httptest.ResponseRecorder, code int) {
		t.Helper()
		if w.Code != code {
			t.Fatalf("status %d: %s", w.Code, w.Body.String())
		}
	}
	initial := request("session", "", "")
	if !strings.Contains(initial.Body.String(), `"need_login":false`) {
		t.Fatal(initial.Body.String())
	}
	check(request("set-auth", `{"Name":"all","Password":"test-passphrase"}`, ""), 200)
	check(request("set-auth", `{"Name":"off"}`, ""), 401)
	saved, err := loadLogin(dir)
	if err != nil || saved.Scope != "all" || saved.Password != "test-passphrase" {
		t.Fatal("credential did not survive reload")
	}
	info, err := os.Stat(filepath.Join(dir, "auth.json"))
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("settings permissions")
	}
	login := request("login", `{"Password":"test-passphrase"}`, "")
	check(login, 200)
	cookie := login.Result().Cookies()[0]
	check(request("set-auth", `{"Name":"off"}`, cookie.Name+"="+cookie.Value), 200)
	saved, err = loadLogin(dir)
	if err != nil || saved.Scope != "off" || saved.Password != "" {
		t.Fatal("disabled login did not survive reload")
	}
	check(request("wifi-join", `{"Name":"test","Password":"short"}`, ""), 400)
	if err = os.WriteFile(filepath.Join(dir, "auth.json"), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = loadLogin(dir); err == nil {
		t.Fatal("corrupt login configuration accepted")
	}
}

func TestWirelessManagement(t *testing.T) {
	for _, board := range []string{"CMCC-S1", "CMCC-SL1", miniModel} {
		t.Run(board, func(t *testing.T) { checkWirelessManagement(t, board) })
	}
}

func checkWirelessManagement(t *testing.T, board string) {
	oldModel, oldDir, oldAuth := model, configDir, webAuth
	model, configDir, webAuth = board, t.TempDir(), loginConfig{Scope: "off"}
	t.Cleanup(func() { model, configDir, webAuth = oldModel, oldDir, oldAuth })

	request := func(viaUSB bool, action, body string, status int) string {
		t.Helper()
		method := http.MethodGet
		if body != "" {
			method = http.MethodPost
		}
		local, remote := "192.168.1.4", "192.168.1.10"
		if viaUSB {
			local, remote = usbAddress, usbPeer
		}
		r := httptest.NewRequest(method, "http://"+local+"/api/"+action, strings.NewReader(body))
		r.RemoteAddr = net.JoinHostPort(remote, "32000")
		r.Header.Set("X-CMCC-Request", "1")
		r.Header.Set("Content-Type", "application/json")
		r = r.WithContext(context.WithValue(r.Context(), http.LocalAddrContextKey, &net.TCPAddr{IP: net.ParseIP(local), Port: 80}))
		w := httptest.NewRecorder()
		serve(w, r)
		if w.Code != status {
			t.Fatalf("%s %s via USB=%v got %d, want %d: %s", method, action, viaUSB, w.Code, status, w.Body.String())
		}
		return w.Body.String()
	}

	if got := request(false, "security", "", 200); !strings.Contains(got, `"web":"any"`) || !strings.Contains(got, `"editable":true`) {
		t.Fatal(got)
	}
	request(false, "wifi-provision", `{"value":2}`, 400)
	request(false, "wifi-radio", `{"value":2}`, 400)
	request(false, "security", `{"web":"usb"}`, 200)
	request(false, "session", "", 403)
	request(true, "security", `{"web":"any"}`, 200)
	request(false, "set-auth", `{"Name":"wifi","Password":"test-passphrase"}`, 200)
	request(false, "security", "", 401)
	request(true, "security", "{\"web\":\"usb\"}", 200)
	request(false, "session", "", 403)
	request(true, "security", "", 200)
	request(true, "security", `{"web":"any"}`, 200)
	if got := request(false, "session", "", 200); !strings.Contains(got, `"listen":"any"`) || !strings.Contains(got, `"need_login":true`) {
		t.Fatal(got)
	}
}

func TestWifiJoinResult(t *testing.T) {
	oldModel, oldDir, oldAuth := model, configDir, webAuth
	model, configDir, webAuth = "CMCC-S1", t.TempDir(), loginConfig{Scope: "all", Password: "test-passphrase"}
	defer func() {
		model, configDir, webAuth = oldModel, oldDir, oldAuth
		cmccProvision.joinID, cmccProvision.origin, cmccProvision.result, cmccProvision.ip = "", "", "", ""
		cmccProvision.expires = time.Time{}
	}()
	const origin = "http://" + setupAddr
	cmccProvision.joinID, cmccProvision.origin = randomID(), origin
	cmccProvision.result, cmccProvision.ip = "connected", "192.168.1.4"
	cmccProvision.expires = time.Now().Add(time.Minute)
	request := func(host, from, id string, want int) {
		t.Helper()
		r := httptest.NewRequest("GET", "http://"+host+"/setup-result?id="+id, nil)
		r.Header.Set("Origin", from)
		r = r.WithContext(context.WithValue(r.Context(), http.LocalAddrContextKey, &net.TCPAddr{IP: net.ParseIP(cmccProvision.ip), Port: 80}))
		w := httptest.NewRecorder()
		serve(w, r)
		allowed := w.Header().Get("Access-Control-Allow-Origin")
		if w.Code != want || (want == 200 && (allowed != origin || !strings.Contains(w.Body.String(), `"ip":"192.168.1.4"`))) || (want != 200 && allowed != "") {
			t.Fatalf("unexpected join response %d %s %s", w.Code, allowed, w.Body.String())
		}
	}
	request(cmccProvision.ip, origin, cmccProvision.joinID, 200)
	if host := speakerLocalHost(); host != "" {
		request(host, origin, cmccProvision.joinID, 200)
	}
	request("other.example", origin, cmccProvision.joinID, 403)
	request(cmccProvision.ip, "http://other.example", cmccProvision.joinID, 404)
	request(cmccProvision.ip, origin, "bad", 404)
	cmccProvision.expires = time.Now().Add(-time.Second)
	request(cmccProvision.ip, origin, cmccProvision.joinID, 404)
}

func TestSpeakerOSManagement(t *testing.T) {
	oldModel, oldDir, oldAuth, oldRust, oldSessions := model, configDir, webAuth, rustMixer, sessions
	model, configDir, webAuth, rustMixer, sessions = "CMCC-S1", t.TempDir(), loginConfig{Scope: "off"}, true, map[string]time.Time{}
	t.Cleanup(func() {
		model, configDir, webAuth, rustMixer, sessions = oldModel, oldDir, oldAuth, oldRust, oldSessions
	})
	const lan, client = "192.168.1.4", "192.168.1.10"
	cookie := ""
	request := func(local, peer, method, path, body string, status int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, "http://"+local+path, strings.NewReader(body))
		r.RemoteAddr = net.JoinHostPort(peer, "32000")
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-CMCC-Request", "1")
		r.Header.Set("Origin", "http://"+local)
		r.Header.Set("X-Forwarded-For", usbPeer)
		if cookie != "" {
			r.AddCookie(&http.Cookie{Name: "cmcc", Value: cookie})
		}
		r = r.WithContext(context.WithValue(r.Context(), http.LocalAddrContextKey, &net.TCPAddr{IP: net.ParseIP(local), Port: 80}))
		w := httptest.NewRecorder()
		serve(w, r)
		if w.Code != status {
			t.Fatalf("%s %s got %d, want %d: %s", method, path, w.Code, status, w.Body.String())
		}
		return w
	}
	if err := os.WriteFile(filepath.Join(configDir, "web-listen"), []byte("usb"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/", "/sl1"} {
		body := request(lan, client, "GET", path, "", 200).Body.String()
		if !strings.Contains(body, "<body data-speaker-os>") || !strings.Contains(body, `src="/speaker.js"`) ||
			strings.Contains(body, `href="/remote/"`) || strings.Contains(body, `data-i18n="auth.all"`) ||
			strings.Contains(body, `data-i18n="auth.kindPassword"`) {
			t.Fatal("expected Go dashboard with optional Wi-Fi PIN")
		}
	}
	for _, path := range []string{"/remote", "/remote/"} {
		if request(lan, client, "GET", path, "", 302).Header().Get("Location") != "/" {
			t.Fatal("wrong dashboard redirect")
		}
	}
	for _, path := range []string{"/api/session", "/api/security", "/api/clock", "/api/pairing"} {
		request(lan, client, "GET", path, "", 200)
		request(usbAddress, usbPeer, "GET", path, "", 200)
	}
	request(lan, client, "POST", "/api/security", `{"web":"usb"}`, 400)
	for _, bad := range []string{`{"name":"all","password":"123456"}`, `{"name":"wifi","password":"12345"}`, `{"name":"wifi","password":"a23456"}`, `{"name":"wifi","password":"1234567001234"}`} {
		request(lan, client, "POST", "/api/set-auth", bad, 400)
	}
	request(lan, client, "POST", "/api/usb-auto", `{"value":0}`, 400)
	request(lan, client, "POST", "/api/password", `{"password":"123456"}`, 400)
	request(lan, client, "POST", "/api/set-auth", `{"name":"wifi","password":"01234567"}`, 200)
	saved, err := loadLogin(configDir)
	if err != nil || saved.PINHash == "" || saved.Password != "" {
		t.Fatal("PIN was not protected")
	}
	webAuth = saved
	request(usbAddress, client, "GET", "/api/security", "", 401)
	request(lan, usbPeer, "GET", "/api/security", "", 401)
	request(usbAddress, usbPeer, "GET", "/api/security", "", 200)
	for _, path := range []string{"v1/audio", "v1/audio/events", "security", "voice", "state", "firmware-status", "now-playing", "clock", "pairing"} {
		request(lan, client, "GET", "/api/"+path, "", 401)
	}
	request(lan, client, "PUT", "/api/v1/audio/microphone", `{"muted":true}`, 401)
	request(lan, client, "POST", "/api/set-auth", `{"name":"off"}`, 401)
	request(lan, client, "POST", "/api/login", `{"password":"123456"}`, 401)
	res := request(lan, client, "POST", "/api/login", `{"password":"01234567"}`, 200)
	cookie = res.Result().Cookies()[0].Value
	request(lan, client, "GET", "/api/security", "", 200)
	request(lan, client, "POST", "/api/set-auth", `{"name":"wifi","password":"654321"}`, 200)
	request(lan, client, "GET", "/api/security", "", 401)
	request(usbAddress, usbPeer, "POST", "/api/set-auth", `{"name":"off"}`, 200)
	request(lan, client, "GET", "/api/security", "", 200)
	webAuth = loginConfig{Scope: "all", Password: "old password"}
	request(lan, client, "GET", "/api/security", "", 401)
	request(usbAddress, usbPeer, "GET", "/api/security", "", 200)
	request(lan, client, "POST", "/api/login", `{"password":"old password"}`, 200)
}
