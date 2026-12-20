// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"mime"
	"net"
	"net/http"
	"os"
	"strings"
	"time"
)

const remoteDir = "/usr/share/cmcc-speaker-ui/"

var remoteClient = speakerClient("/run/cmcc-sserverd/api.sock")

func speakerClient(socket string) *http.Client {
	return &http.Client{
		Timeout:       4 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport: &http.Transport{
			DisableKeepAlives: true, DisableCompression: true, MaxConnsPerHost: 2,
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return (&net.Dialer{}).DialContext(ctx, "unix", socket)
			},
		},
	}
}

// The API is independent of the optional signed UI. The embedded dashboard
// and its login form stay available even when no service slot is active.
func serveRemote(w http.ResponseWriter, r *http.Request) bool {
	if r.Method == http.MethodGet {
		switch r.URL.Path {
		case "/remote", "/remote/":
			if !exists(serviceUI() + "index.html") {
				// Keep the fragment of existing bookmarks.
				http.Redirect(w, r, "/", http.StatusFound)
			} else if r.URL.Path == "/remote" {
				http.Redirect(w, r, "/remote/", http.StatusFound)
			} else {
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				http.ServeFile(w, r, serviceUI()+"index.html")
			}
			return true
		case "/remote/app.js", "/remote/style.css", "/remote/speaker.svg":
			// Minimal Buildroot images may not have an /etc/mime.types database.
			kind := "text/javascript; charset=utf-8"
			switch r.URL.Path {
			case "/remote/style.css":
				kind = "text/css; charset=utf-8"
			case "/remote/speaker.svg":
				kind = "image/svg+xml"
			}
			w.Header().Set("Content-Type", kind)
			w.Header().Set("X-Content-Type-Options", "nosniff")
			path := serviceUI() + strings.TrimPrefix(r.URL.Path, "/remote/")
			if r.URL.Path == "/remote/speaker.svg" {
				http.ServeFile(w, r, path)
			} else {
				servePackedUI(w, r, path+".gz")
			}
			return true
		case "/api/now-playing", "/api/clock", "/api/pairing":
			if !session(r) {
				fail(w, 401, "login required")
				return true
			}
			// Avoid polling /state: it also runs hardware discovery and reads
			// unrelated Wi-Fi, mixer and library state on every request.
			switch r.URL.Path {
			case "/api/now-playing":
				reply(w, 200, map[string]any{"music": currentMusic(), "media": mediaStatus()})
			case "/api/clock":
				reply(w, 200, speakerClock.view(time.Now()))
			case "/api/pairing":
				reply(w, 200, pairStatus())
			}
			return true
		}
	}
	if !strings.HasPrefix(r.URL.Path, "/api/v1/") {
		return false
	}
	serveSpeakerAPI(w, r, remoteClient)
	return true
}

func serveSpeakerAPI(w http.ResponseWriter, r *http.Request, client *http.Client) {
	w.Header().Set("Cache-Control", "no-store")
	if !session(r) {
		fail(w, 401, "login required")
		return
	}
	method := "GET"
	switch r.URL.Path {
	case "/api/v1/health", "/api/v1/device/capabilities", "/api/v1/device/runtime", "/api/v1/audio":
	case "/api/v1/audio/events":
		// Activity timestamps share the live diagnostic download's access policy.
		if !reportAccess(r) {
			fail(w, 403, "diagnostics_restricted")
			return
		}
	case "/api/v1/audio/microphone":
		if !reportAccess(r) {
			fail(w, 403, "microphone_restricted")
			return
		}
		method = "PUT"
	case "/api/v1/audio/volume", "/api/v1/audio/mute":
		method = "PUT"
	default:
		fail(w, 404, "unknown_route")
		return
	}
	if r.Method != method {
		fail(w, 405, "method_not_allowed")
		return
	}
	if r.URL.RawQuery != "" || r.URL.RawPath != "" {
		fail(w, 400, "invalid_request")
		return
	}
	if method == "PUT" {
		if r.Header.Get("X-CMCC-Request") != "1" || r.Header.Get("Origin") != "http://"+r.Host {
			fail(w, 403, "invalid_origin")
			return
		}
		if kind, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || kind != "application/json" {
			fail(w, 415, "expected_json")
			return
		}
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 128))
	if err != nil {
		fail(w, 413, "request_too_large")
		return
	}
	if method == "GET" && len(body) > 0 {
		fail(w, 400, "invalid_request")
		return
	}
	req, err := http.NewRequestWithContext(r.Context(), method, "http://localhost"+r.URL.Path, bytes.NewReader(body))
	if err != nil {
		fail(w, 400, "invalid_request")
		return
	}
	if method == "PUT" {
		req.Header.Set("Content-Type", "application/json")
	}
	// The migration adapter can call back over the media socket. Hold no board locks here.
	res, err := client.Do(req)
	if err != nil {
		fail(w, 503, "speaker_unavailable")
		return
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, 4097))
	if err != nil || len(data) > 4096 || !json.Valid(data) || (res.StatusCode != 200 && res.StatusCode < 400) {
		fail(w, 502, "invalid_speaker_reply")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(res.StatusCode)
	_, _ = w.Write(data)
}

// JS and CSS are precompressed on the build host. Stream directly to browsers.
// Keep a bounded-memory identity representation for clients such as BusyBox.
func servePackedUI(w http.ResponseWriter, r *http.Request, path string) {
	w.Header().Set("Vary", "Accept-Encoding")
	f, err := os.Open(path)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	for _, coding := range strings.Split(r.Header.Get("Accept-Encoding"), ",") {
		if strings.EqualFold(strings.TrimSpace(coding), "gzip") {
			w.Header().Set("Content-Encoding", "gzip")
			_, _ = io.Copy(w, f)
			return
		}
	}
	reader, err := gzip.NewReader(f)
	if err != nil {
		http.Error(w, "Invalid UI resource", 500)
		return
	}
	defer reader.Close()
	_, _ = io.Copy(w, reader)
}
