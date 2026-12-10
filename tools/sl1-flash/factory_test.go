// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestFactoryBackupGate(t *testing.T) {
	data := bytes.Repeat([]byte{0xa5}, 524288)
	id := sum([]byte("board A"))
	p := &factoryPackage{StockLK: sum(data), digest: sum([]byte("release"))}
	dir := t.TempDir()
	s := &factorySession{pkg: p, dir: dir, device: id, done: make(chan struct{})}
	request := func(method, path, peer string, body []byte) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "http://192.168.77.2/"+path, bytes.NewReader(body))
		r.RemoteAddr = peer + ":30000"
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		return w
	}
	const usb = "192.168.77.1"
	if got := request("GET", "state/"+id, "192.168.1.1", nil).Code; got != http.StatusForbidden {
		t.Fatal(got)
	}
	if got := request("GET", "state/"+sum([]byte("board B")), usb, nil).Code; got != http.StatusConflict {
		t.Fatal(got)
	}
	if got := request("GET", "state/"+id, usb, nil).Body.String(); got != "new" {
		t.Fatal(got)
	}
	if got := request("POST", "backup/"+id, usb, data[:1024]).Code; got != http.StatusUnprocessableEntity {
		t.Fatal(got)
	}
	if got := request("POST", "event/"+id, usb, []byte("UBOOT_OK")).Code; got != http.StatusConflict {
		t.Fatal(got)
	}
	if got := request("POST", "backup/"+id, usb, data).Code; got != http.StatusOK {
		t.Fatal(got)
	}
	if got := request("GET", "state/"+id, usb, nil).Body.String(); got != "resume" {
		t.Fatal(got)
	}
	for _, name := range []string{"ROOTFS2_OK", "BOOTIMG2_OK", "UBOOT_OK"} {
		if got := request("POST", "event/"+id, usb, []byte(name)).Code; got != http.StatusOK {
			t.Fatal(got)
		}
	}
	select {
	case <-s.done:
	default:
		t.Fatal("no readback completion")
	}
	path := filepath.Join(dir, id+"-"+p.digest+"-LK.bin")
	if err := os.WriteFile(path, []byte("incomplete"), 0600); err != nil {
		t.Fatal(err)
	}
	if got := request("GET", "state/"+id, usb, nil).Code; got != http.StatusConflict {
		t.Fatal(got)
	}
}
