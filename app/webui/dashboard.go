// SPDX-License-Identifier: GPL-2.0-only

package main

import (
	"embed"
	"html/template"
	"io"
	"log"
	"net/http"
)

//go:embed assets/*
var assets embed.FS

var dashboard = template.Must(template.ParseFS(assets, "assets/index.html"))

func serveDashboard(w http.ResponseWriter, r *http.Request) bool {
	if r.Method != http.MethodGet {
		return false
	}
	switch r.URL.Path {
	case "/favicon.ico":
		w.WriteHeader(http.StatusNoContent)
		return true
	case "/", "/sl1":
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if err := dashboard.Execute(w, map[string]any{"Model": model, "USB": usbAddress, "SpeakerOS": rustMixer}); err != nil {
			log.Print(err)
		}
		return true
	case "/style.css", "/speaker-eq.css", "/overview-player.css", "/music.css":
		w.Header().Set("Content-Type", "text/css; charset=utf-8")
	case "/s1-pinyin.txt":
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	case "/app.js", "/theme.js", "/speaker.js", "/music.js", "/wifi-result.js":
		w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
	default:
		return false
	}
	f, err := assets.Open("assets" + r.URL.Path)
	if err != nil {
		http.NotFound(w, r)
		return true
	}
	defer f.Close()
	_, _ = io.Copy(w, f)
	return true
}
