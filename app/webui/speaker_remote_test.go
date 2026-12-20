// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestS1RemoteGateway(t *testing.T) {
	old := webAuth
	t.Cleanup(func() { webAuth = old })
	dir, err := os.MkdirTemp("/tmp", "remote-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "api.sock")
	listener, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Host != "localhost" || r.Header.Get("Cookie") != "" || r.Header.Get("Authorization") != "" {
			t.Error("leaked browser headers")
		}
		body, _ := io.ReadAll(r.Body)
		if r.Method == "PUT" && !(string(body) == `{"percent":27}` && r.URL.Path == "/api/v1/audio/volume" ||
			string(body) == `{"muted":true}` && r.URL.Path == "/api/v1/audio/microphone") {
			t.Error("unexpected command")
		}
		_, _ = io.WriteString(w, `{"level":27}`)
	})}
	go server.Serve(listener)
	defer server.Close()
	client := speakerClient(path)
	check := func(method, route, data, origin, marker string, want int) {
		t.Helper()
		req := httptest.NewRequest(method, "http://192.0.2.1/api/v1/"+route, strings.NewReader(data))
		req = req.WithContext(context.WithValue(req.Context(), http.LocalAddrContextKey, &net.TCPAddr{IP: net.ParseIP("192.0.2.1")}))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Cookie", "cmcc=private")
		req.Header.Set("Authorization", "private")
		req.Header.Set("Origin", origin)
		req.Header.Set("X-CMCC-Request", marker)
		res := httptest.NewRecorder()
		serveSpeakerAPI(res, req, client)
		if res.Code != want {
			t.Fatalf("%s %s: got %d want %d", method, route, res.Code, want)
		}
	}
	const origin = "http://192.0.2.1"
	const put = "audio/volume"
	const value = `{"percent":27}`
	webAuth = loginConfig{Scope: "all", Password: "test"}
	check("GET", "audio", "", "", "", 401)
	check("GET", "device/runtime", "", "", "", 401)
	check("GET", "audio/events", "", "", "", 401)
	check("PUT", put, value, origin, "1", 401)
	const mic = "audio/microphone"
	const mute = `{"muted":true}`
	check("PUT", mic, mute, origin, "1", 401)
	webAuth = loginConfig{Scope: "off"}
	check("GET", "audio/events", "", "", "", 403)
	check("PUT", mic, mute, origin, "1", 403)
	addr, peer := usbAddress, usbPeer
	t.Cleanup(func() { usbAddress, usbPeer = addr, peer })
	usbAddress, usbPeer = "192.0.2.1", "192.0.2.1"
	check("GET", "audio/events", "", "", "", 200)
	check("PUT", mic, mute, "", "1", 403)
	check("PUT", mic, mute, origin, "", 403)
	check("GET", mic, "", "", "", 405)
	check("PUT", mic, mute, origin, "1", 200)
	check("GET", "audio/events?limit=10", "", "", "", 400)
	check("PUT", "audio/events", "{}", origin, "1", 405)
	usbAddress, usbPeer = addr, peer
	check("GET", "audio?override=1", "", "", "", 400)
	check("GET", "audio", "{}", "", "", 400)
	check("GET", "unknown", "", "", "", 404)
	check("POST", put, value, origin, "1", 405)
	check("PUT", put, value, "", "1", 403)
	check("PUT", put, value, "http://elsewhere.invalid", "1", 403)
	check("PUT", put, value, origin, "", 403)
	check("PUT", put, strings.Repeat("0", 129), origin, "1", 413)
	check("GET", "audio", "", "", "", 200)
	check("PUT", "device/runtime", "{}", origin, "1", 405)
	check("GET", "device/runtime?pid=1", "", "", "", 400)
	check("GET", "device/runtime", "", "", "", 200)
	check("PUT", put, value, origin, "1", 200)
	if n := calls.Load(); n != 5 {
		t.Fatalf("forwarded %d requests", n)
	}
	server.Close()
	check("PUT", put, value, origin, "1", 503)
	if socketVolumeOrigin("/run/cmcc-sserverd/reply-123-0").name != "sserverd" {
		t.Fatal("missing Rust audio trace label")
	}
}

func TestS1InstalledUI(t *testing.T) {
	if s1KeywordLabels("h é @和苗和苗\n# @ignored\n h ǎo @你好 # test") != "和苗和苗、你好" {
		t.Fatal("KWS labels")
	}
	var data bytes.Buffer
	gzipWriter := gzip.NewWriter(&data)
	if _, err := gzipWriter.Write([]byte("script")); err != nil {
		t.Fatal(err)
	}
	if err := gzipWriter.Close(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "app.js.gz")
	if err := os.WriteFile(path, data.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	for _, accept := range []string{"", "gzip;q=0", "gzip, deflate, br"} {
		r := httptest.NewRequest("GET", "/remote/app.js", nil)
		r.Header.Set("Accept-Encoding", accept)
		w := httptest.NewRecorder()
		servePackedUI(w, r, path)
		if w.Code != 200 || w.Header().Get("Vary") != "Accept-Encoding" {
			t.Fatal(w.Code)
		}
		if accept == "gzip, deflate, br" {
			if w.Header().Get("Content-Encoding") != "gzip" || !bytes.Equal(w.Body.Bytes(), data.Bytes()) {
				t.Fatal("compressed response")
			}
		} else if w.Body.String() != "script" || w.Header().Get("Content-Encoding") != "" {
			t.Fatal("identity response")
		}
	}
}
