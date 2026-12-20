// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"net"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestSatelliteDatagramCredentials(t *testing.T) {
	a := &net.UnixAddr{Name: filepath.Join(t.TempDir(), "media"), Net: "unixgram"}
	server, err := net.ListenUnixgram("unixgram", a)
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	control, err := enableSatelliteCredentials(server)
	if err != nil {
		t.Fatal(err)
	}
	client, err := net.DialUnix("unixgram", nil, a)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if err := server.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
		t.Fatal(err)
	}
	for _, frame := range [][]byte{[]byte("L1EV3"), make([]byte, 256)} {
		if _, err := client.Write(frame); err != nil {
			t.Fatal(err)
		}
		var buf [129]byte
		_, n, flags, _, err := server.ReadMsgUnix(buf[:], control)
		if err != nil {
			t.Fatal(err)
		}
		pid, ok := volumeSender(control[:n], flags)
		if ok != (len(frame) == 5) || pid != os.Getpid() || isSatelliteProcess(pid) {
			t.Fatalf("flags=%d pid=%d valid=%t", flags, pid, ok)
		}
	}
	if _, ok := volumeSender(nil, 0); ok {
		t.Fatal("missing credentials accepted")
	}
	if _, ok := volumeSender(control, syscall.MSG_CTRUNC); ok {
		t.Fatal("truncated credentials accepted")
	}
}
