// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestReportPrivacyAndLimits(t *testing.T) {
	text := "[1] UBIFS error on 192.0.2.1 02:12:34:56:78:9a\nssid=secret-network\nKernel command line: key=private\nhttps://alice:pass@nas/test\n"
	clean := cleanKernel(text)
	if !strings.Contains(clean, "UBIFS error") || strings.ContainsAny(clean, "@=") || strings.Contains(clean, "192.") || strings.Contains(clean, "02:12") {
		t.Fatalf("unexpected kernel text: %s", clean)
	}
	if summary := serviceSummary(text); !strings.Contains(summary, "error=1") || strings.Contains(summary, "alice") {
		t.Fatal(summary)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "service.log")
	if err := os.WriteFile(path, []byte("private-data\nfailure"), 0600); err != nil {
		t.Fatal(err)
	}
	if got := readReportTail(path, 7); got != "failure" {
		t.Fatal(got)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}
	if readReportTail(link, 100) != "" {
		t.Fatal("diagnostic followed symlink")
	}
}

func TestReportRequiresUSBAndSession(t *testing.T) {
	old := webAuth
	t.Cleanup(func() { webAuth = old })
	for _, c := range []struct {
		peer, scope, header string
		status              int
	}{
		{"192.0.2.2", "off", "1", 403}, {usbPeer, "all", "1", 401}, {usbPeer, "off", "", 403}, {usbPeer, "off", "1", 200},
	} {
		webAuth = loginConfig{Scope: c.scope}
		r := httptest.NewRequest("POST", "http://"+usbAddress+"/api/diagnostics", nil)
		r.RemoteAddr = net.JoinHostPort(c.peer, "31000")
		r.Header.Set("X-CMCC-Request", c.header)
		r = r.WithContext(context.WithValue(r.Context(), http.LocalAddrContextKey, &net.TCPAddr{IP: net.ParseIP(usbAddress), Port: 80}))
		w := httptest.NewRecorder()
		serve(w, r)
		if w.Code != c.status {
			t.Fatalf("%+v: HTTP %d", c, w.Code)
		}
		if w.Code == 200 && (!strings.Contains(w.Body.String(), "[dmesg]") || w.Body.Len() > 3*reportLimit+100) {
			t.Fatal("bad report")
		}
	}
}

func TestDashboardAssets(t *testing.T) {
	old := model
	t.Cleanup(func() { model = old })
	refs := regexp.MustCompile(`(?:src|href)="(/[^"#]+\.(?:js|css))"`)
	for _, model = range []string{"CMCC-S1", "CMCC-SL1", miniModel} {
		w := httptest.NewRecorder()
		serveDashboard(w, httptest.NewRequest("GET", "/", nil))
		html := w.Body.String()
		if !strings.Contains(html, "<title>"+model+"</title>") || !strings.Contains(html, `id="report-export"`) {
			t.Fatal(model)
		}
		for _, pair := range refs.FindAllStringSubmatch(html, -1) {
			out := httptest.NewRecorder()
			if !serveDashboard(out, httptest.NewRequest("GET", pair[1], nil)) || out.Code != 200 || out.Body.Len() == 0 {
				t.Fatal(pair[1])
			}
		}
	}
}
