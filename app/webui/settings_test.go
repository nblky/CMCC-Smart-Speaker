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
)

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
		r.Header.Set("X-SL1-Request", "1")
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
	check(request("wifi-join", `{"Name":"test","Password":"test-passphrase"}`, ""), 409)
	if err = os.WriteFile(filepath.Join(dir, "auth.json"), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = loadLogin(dir); err == nil {
		t.Fatal("corrupt login configuration accepted")
	}
}

func TestMiniS1SecurityRequiresUSBForChanges(t *testing.T) {
	oldModel, oldDir, oldAuth := model, configDir, webAuth
	model, configDir, webAuth = "MINI-S1", t.TempDir(), loginConfig{Scope: "off"}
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
		r.Header.Set("X-SL1-Request", "1")
		r.Header.Set("Content-Type", "application/json")
		r = r.WithContext(context.WithValue(r.Context(), http.LocalAddrContextKey, &net.TCPAddr{IP: net.ParseIP(local), Port: 80}))
		w := httptest.NewRecorder()
		serve(w, r)
		if w.Code != status {
			t.Fatalf("%s %s via USB=%v got %d, want %d: %s", method, action, viaUSB, w.Code, status, w.Body.String())
		}
		return w.Body.String()
	}

	if got := request(false, "security", "", 200); !strings.Contains(got, `"web":"any"`) || !strings.Contains(got, `"editable":false`) {
		t.Fatal(got)
	}
	request(false, "security", "{\"web\":\"usb\"}", 403)
	request(false, "set-auth", "{\"Name\":\"wifi\",\"Password\":\"test-passphrase\"}", 403)
	request(true, "set-auth", "{\"Name\":\"wifi\",\"Password\":\"test-passphrase\"}", 200)
	request(false, "security", "", 401)
	request(true, "security", "{\"web\":\"usb\"}", 200)
	request(false, "session", "", 403)
	request(true, "security", "", 200)
	request(true, "security", `{"web":"any"}`, 200)
	if got := request(false, "session", "", 200); !strings.Contains(got, `"listen":"any"`) || !strings.Contains(got, `"need_login":true`) {
		t.Fatal(got)
	}
}
