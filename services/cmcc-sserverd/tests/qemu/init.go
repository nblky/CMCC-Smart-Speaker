// SPDX-License-Identifier: GPL-2.0-only
//go:build linux

// PID 1 for the S1 test initramfs. No device or host filesystems are mounted.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

const api = "/run/cmcc-sserverd/api.sock"

func check(err error) {
	if err != nil {
		panic(err)
	}
}

func launch(binary, socket string) *exec.Cmd {
	cmd := exec.Command(binary)
	cmd.Stderr, cmd.Stdout = os.Stderr, os.Stdout
	check(cmd.Start())
	for i := 0; i < 150; i++ {
		if _, err := os.Stat(socket); err == nil {
			return cmd
		}
		time.Sleep(40 * time.Millisecond)
	}
	panic("timeout waiting for " + socket)
}

var client = http.Client{
	Timeout: 5 * time.Second,
	Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", api)
	}},
}

func expect(path, body string, code int, key string, want any) {
	method := "GET"
	if body != "" {
		method = "PUT"
	}
	req, err := http.NewRequest(method, "http://localhost/api/v1/"+path, strings.NewReader(body))
	check(err)
	req.Header.Set("Content-Type", "application/json")
	res, err := client.Do(req)
	check(err)
	defer res.Body.Close()
	raw, err := io.ReadAll(res.Body)
	check(err)
	fmt.Printf("%s %s %d %s\n", method, path, res.StatusCode, raw)
	var values map[string]any
	check(json.Unmarshal(raw, &values))
	if res.StatusCode != code || values[key] != want {
		panic(fmt.Sprintf("expected HTTP %d with %s=%v", code, key, want))
	}
}

func metrics(pid int) {
	for _, file := range []string{"status", "smaps_rollup"} {
		data, err := os.ReadFile(fmt.Sprintf("/proc/%d/%s", pid, file))
		if file == "smaps_rollup" && os.IsNotExist(err) {
			continue
		}
		check(err)
		for _, line := range strings.Split(string(data), "\n") {
			key, _, _ := strings.Cut(line, ":")
			switch key {
			case "Pss", "VmRSS", "RssAnon", "Threads":
				fmt.Println("S1-RUST", line)
			}
		}
	}
}

func main() {
	if filepath.Base(os.Args[0]) == "amixer" {
		return // QEMU has no S1 mixer. Exercise the real cmcc-web state machine.
	}
	if os.Getpid() != 1 {
		panic("only run as /init in the test VM")
	}
	defer func() {
		if err := recover(); err != nil {
			fmt.Println("FAIL", err)
		}
		syscall.Reboot(syscall.LINUX_REBOOT_CMD_POWER_OFF)
	}()
	check(syscall.Mount("proc", "/proc", "proc", 0, ""))
	check(os.Setenv("CMCC_MODEL", "CMCC-S1"))
	check(os.Setenv("CMCC_USB_IP", "192.168.78.1"))
	check(os.Setenv("CMCC_USB_PEER", "192.168.78.2"))
	check(os.Setenv("PATH", "/bin"))
	check(os.Symlink("/init", "/bin/amixer"))
	web := launch("/cmcc-web", "/run/cmcc-media-volume.sock")
	rust := launch("/cmcc-sserverd", api)
	metrics(rust.Process.Pid)
	expect("health", "", 200, "model", "CMCC-S1")
	expect("device/capabilities", "", 200, "api_version", 1.0)
	expect("audio", "", 200, "level", 33.0)
	expect("audio/volume", `{"percent":41}`, 200, "level", 41.0)
	expect("audio/mute", `{"muted":true}`, 200, "level", 0.0)
	expect("audio/microphone", `{"muted":true}`, 200, "micMuted", true)
	expect("audio/microphone", `{"muted":false}`, 200, "level", 0.0)
	expect("audio/mute", `{"muted":false}`, 200, "level", 41.0)
	expect("audio/volume", `{"percent":101}`, 400, "error", "invalid_request")
	expect("audio", "", 200, "level", 41.0)
	metrics(rust.Process.Pid)

	mcp := exec.Command("/cmcc-sserverd-mcp", "--mcp-stdio")
	mcp.Stdin = strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"guest","version":"1"}}}
{"jsonrpc":"2.0","method":"notifications/initialized"}
{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"speaker_set_volume","arguments":{"percent":27}}}
`)
	mcp.Stdout, mcp.Stderr = os.Stdout, os.Stderr
	check(mcp.Run())
	expect("audio", "", 200, "level", 27.0)
	check(web.Process.Kill())
	web.Wait()
	expect("audio", "", 503, "error", "audio_unavailable")
	expect("health", "", 200, "model", "CMCC-S1")
	fmt.Println("CMCC_S1_ARM64_RUST_OK")
}
