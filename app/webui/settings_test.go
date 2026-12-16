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
