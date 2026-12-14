// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/eclipse/paho.golang/paho"
)

type musicTransport func(*http.Request) (*http.Response, error)

func (f musicTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestQQAppLogin(t *testing.T) {
	oldDir, oldClient := configDir, platformClient
	configDir = t.TempDir()
	ctx := context.Background()
	flow := cloudLogins["qq"]
	defer func() { flow.clear(); configDir, platformClient = oldDir, oldClient }()
	canceled := false
	app := &qqAppLogin{events: make(chan *paho.Publish, 4), cancel: func() { canceled = true }}
	flow.qrLogin = qrLogin{id: "current", key: "ticket", app: app, deadline: time.Now().Add(time.Minute)}
	platformClient = &http.Client{Transport: musicTransport(func(r *http.Request) (*http.Response, error) {
		var body struct {
			Comm struct{ TmeLoginType int }
			Call struct {
				Method string
				Param  struct {
					QRCodeID, Token string
					MusicID         int64
				}
			} `json:"req_0"`
		}
		if r.URL.Host != "u.y.qq.com" || json.NewDecoder(r.Body).Decode(&body) != nil || body.Comm.TmeLoginType != 6 || body.Call.Method != "Login" || body.Call.Param.QRCodeID != "ticket" || body.Call.Param.MusicID != 123 || body.Call.Param.Token != "one-use" {
			t.Fatal("unexpected exchange")
		}
		data := `{"code":0,"req_0":{"code":0,"data":{"musicid":"123","musickey":"granted","expired_at":"2100000000000","login_type":2}}}`
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(data))}, nil
	})}
	check := func(action, id, want string) {
		t.Helper()
		status, err := musicLogin(ctx, action, "qq", id)
		if err != nil || status != want {
			t.Fatalf("%s returned %v, %v", action, status, err)
		}
	}
	check("cancel", "stale", "expired")
	check("poll", "current", "waiting")
	app.events <- &paho.Publish{Properties: &paho.PublishProperties{User: paho.UserProperties{{Key: "type", Value: "scanned"}}}}
	check("poll", "current", "confirm")
	if canceled || musicSignedIn("qq") {
		t.Fatal("login completed before approval")
	}
	app.events <- &paho.Publish{Properties: &paho.PublishProperties{User: paho.UserProperties{{Key: "type", Value: "cookies"}}}, Payload: []byte(`{"cookies":{"qqmusic_uin":{"value":"123"},"qqmusic_key":{"value":"one-use"}}}`)}
	check("poll", "current", "ok")
	a := readMusicAccount("qq")
	if !canceled || a.UIN != 123 || a.Session != "granted" || a.Expires != 2100000000 || a.LoginType != 2 {
		t.Fatal("incorrect account persistence or login cleanup")
	}
	check("poll", "current", "expired")
}

func TestQQCheckURL(t *testing.T) {
	base := "https://ssl.ptlogin2.graph.qq.com/check_sig"
	for _, bad := range []string{base, "https://invalid.test/check_sig?uin=1&ptsigx=2", base + "?uin=0&ptsigx=2",
		base + "?uin=123&ptsigx=abc&s_url=https://invalid.test", base + "?uin=123&ptsigx=abc&ptsigx=xyz"} {
		if _, err := qqCheckURL(bad); err == nil {
			t.Fatal("invalid callback accepted")
		}
	}
	link, err := qqCheckURL(base + `?uin=123\x26ptsigx=abc%2Bxyz\x26service=ptqrlogin`)
	if err != nil || link != base+"?uin=123&ptsigx=abc%2Bxyz&service=ptqrlogin" {
		t.Fatal("invalid callback parameters")
	}
}

func TestMobileQQSession(t *testing.T) {
	oldDir, oldClient := configDir, platformClient
	configDir = t.TempDir()
	flow := cloudLogins["qq"]
	defer func() { flow.clear(); configDir, platformClient = oldDir, oldClient }()
	client := *platformClient
	platformClient = &client
	const callback = "https://ssl.ptlogin2.graph.qq.com/check_sig?uin=123&ptsigx=a%2Bb&ptredirect=1&service=ptqrlogin"
	client.Transport = musicTransport(func(r *http.Request) (*http.Response, error) {
		resp := &http.Response{StatusCode: 200, Header: make(http.Header)}
		var body string
		switch r.URL.Path {
		case "/ptqrshow":
			resp.Header.Add("Set-Cookie", "qrsig=ticket; Domain=ptlogin2.qq.com; Path=/; Secure")
			body = "\x89PNG\r\n\x1a\n"
		case "/ptqrlogin":
			if c, err := r.Cookie("qrsig"); err != nil || c.Value != "ticket" {
				t.Fatal("missing QR cookie")
			}
			resp.Header.Add("Set-Cookie", "session=test; Domain=qq.com; Path=/; Secure")
			body = "ptuiCB('0','0','" + callback + "')"
		case "/check_sig":
			if r.URL.String() != callback || r.Header.Get("Cookie") != "session=test" {
				t.Fatal("callback or cookie scope changed")
			}
			resp.StatusCode = 302
			resp.Header.Set("Location", "https://graph.qq.com/oauth2.0/login_jump")
			resp.Header.Add("Set-Cookie", "p_skey=test-key; Domain=graph.qq.com; Path=/; Secure")
		case "/oauth2.0/authorize":
			if r.FormValue("g_tk") != qqHash("test-key", 5381) || r.FormValue("state") == "" || len(r.Cookies()) != 2 {
				t.Fatal("missing authorization session")
			}
			resp.StatusCode = 302
			resp.Header.Set("Location", "https://y.qq.com/portal/wx_redirect.html?code=accepted&state="+r.FormValue("state"))
		case "/cgi-bin/musicu.fcg":
			if r.Header.Get("Cookie") != "" {
				t.Fatal("PTLogin cookies carried into music exchange")
			}
			body = `{"code":0,"req_0":{"code":0,"data":{"musicid":"123","musickey":"granted"}}}`
		default:
			t.Fatal("unexpected login request")
		}
		resp.Body = io.NopCloser(strings.NewReader(body))
		return resp, nil
	})
	ctx := context.Background()
	if _, err := startMusicLogin(ctx, "qq", ""); err != nil {
		t.Fatal(err)
	}
	id := flow.id
	status, err := musicLogin(ctx, "poll", "qq", id)
	if err != nil || status != "ok" || !musicSignedIn("qq") || flow.qqClient != nil {
		t.Fatalf("wrong login result %v, %v", status, err)
	}
	if status, err := musicLogin(ctx, "poll", "qq", id); status != "expired" || err != nil {
		t.Fatal("old login is still active")
	}
}

func TestMusicShareBoundary(t *testing.T) {
	for _, bad := range []string{"..", "/other", "Music/../secret", "a//b", `album\..\secret`, "track:other", "a\x00b"} {
		if validMusicPath(bad) {
			t.Fatal(bad)
		}
	}
	for _, u := range []string{"nfs://127.0.0.1/media", "smb://u:p@192.168.1.1/music", "smb://192.168.1.1/music/secret", "nfs://192.168.1.1/a/%2e%2e"} {
		if _, err := (musicShare{URL: u}).address(); err == nil {
			t.Fatal(u)
		}
	}
	f := shareFile{strings.NewReader("123456"), 6}
	if n, err := f.Seek(-1, 2); err != nil || n != 5 {
		t.Fatalf("range seek %d, %v", n, err)
	}
}

func TestMusicFocusIgnoresStaleSamples(t *testing.T) {
	now := time.Now()
	musicPlayer.Lock()
	musicPlayer.started = now
	musicPlayer.status = musicStatus{State: "playing", Source: "radio"}
	musicPlayer.Unlock()
	defer stopMusicSource("radio")
	if !followMusicFocus(now.Add(-time.Second), true) {
		t.Fatal("old receiver sample paused new track")
	}
	if followMusicFocus(now.Add(time.Second), true) || currentMusic().State != "paused" {
		t.Fatal("new receiver did not take over")
	}
}

func TestMusicCredentials(t *testing.T) {
	old := configDir
	configDir = t.TempDir()
	defer func() { configDir = old }()
	for file, data := range map[string]string{"music-qq.json": `{"session":"private-value"}`, "music-share.json": `{"password":"private-value"}`} {
		if err := os.WriteFile(filepath.Join(configDir, file), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	ctx := context.Background()
	result, err := musicAction(ctx, "settings", musicRequest{})
	b, _ := json.Marshal(result)
	if err != nil || strings.Contains(string(b), "private-value") || !musicSignedIn("qq") {
		t.Fatal("invalid music settings")
	}
	if _, err = musicLogin(ctx, "logout", "qq", ""); err != nil || musicSignedIn("qq") {
		t.Fatal("logout failed")
	}
	if status, err := musicLogin(ctx, "poll", "qq", "old"); err != nil || status != "expired" {
		t.Fatal("stale QR session")
	}
}
