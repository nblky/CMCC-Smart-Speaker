// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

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
