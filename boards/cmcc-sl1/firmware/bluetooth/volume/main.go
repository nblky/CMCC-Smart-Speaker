// SPDX-License-Identifier: GPL-2.0-only
// Synchronize the SL1 panel with the single A2DP stream selected for playback.
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"
)

type panelState struct {
	Level, Percent, AVRCPVolume, GainCentiDb int
	MediaMuted                               bool
}

func panel(request string) (panelState, error) {
	var s panelState
	local := net.UnixAddr{Name: fmt.Sprintf("@sl1-bt-%d", os.Getpid()), Net: "unixgram"}
	c, err := net.DialUnix("unixgram", &local, &net.UnixAddr{Name: "/run/sl1-panel.sock", Net: "unixgram"})
	if err != nil {
		return s, err
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(150 * time.Millisecond))
	if _, err = c.Write([]byte(request)); err != nil {
		return s, err
	}
	var buf [512]byte
	n, err := c.Read(buf[:])
	if err != nil {
		return s, err
	}
	if err = json.Unmarshal(buf[:n], &s); err != nil || s.Percent < 1 || s.Percent > 100 || s.GainCentiDb > 0 || s.GainCentiDb < -6000 {
		return s, fmt.Errorf("bad panel state %q", buf[:n])
	}
	return s, nil
}

func run(name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	b, err := exec.CommandContext(ctx, name, args...).CombinedOutput()
	return strings.TrimSpace(string(b)), err
}

func watch(lines chan<- string) {
	defer close(lines)
	cmd := exec.Command("bluealsa-cli", "monitor", "--properties=Volume,Running")
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return
	}
	cmd.Stderr = os.Stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGTERM}
	if cmd.Start() != nil {
		return
	}
	scanner := bufio.NewScanner(pipe)
	for scanner.Scan() {
		lines <- scanner.Text()
	}
	cmd.Wait()
}

func focusedPCM() string {
	device, _ := os.ReadFile("/run/cmcc-bt/focus")
	if !strings.HasPrefix(string(device), "/org/bluez/hci0/dev_") {
		return ""
	}
	return "/org/bluealsa/" + strings.TrimPrefix(string(device), "/org/bluez/") + "/a2dpsnk/source"
}

func main() {
	if len(os.Args) > 1 {
		s, err := panel(strings.Join(os.Args[1:], " "))
		if err != nil {
			log.Fatal(err)
		}
		fmt.Printf("level=%d percent=%d mute=%t\n", s.Level, s.Percent, s.MediaMuted)
		return
	}
	lock, err := os.Create("/run/cmcc-bt/volume.lock")
	if err != nil {
		log.Fatal(err)
	}
	defer lock.Close()
	if err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return
	}
	lines := make(chan string, 32)
	go watch(lines)
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	var last panelState
	var path string
	lastSent := -1
	var sentAt time.Time
	writePhone := func(s panelState) {
		if path == "" {
			return
		}
		v := s.AVRCPVolume
		if out, err := run("bluealsa-cli", "volume", path, strconv.Itoa(v)); err != nil {
			log.Printf("volume report: %s", out)
			return
		}
		lastSent = v
		sentAt = time.Now()
	}
	isSink := func(p string) bool { return strings.HasSuffix(p, "/a2dpsnk/source") }
	selectPCM := func(p string) {
		path = p
		lastSent = -1
		if last.Percent != 0 {
			writePhone(last)
		}
	}
	scan := func() {
		out, _ := run("bluealsa-cli", "list-pcms")
		focus := focusedPCM()
		selected := ""
		for _, p := range strings.Fields(out) {
			if isSink(p) && (selected == "" || p == focus) {
				selected = p
			}
		}
		selectPCM(selected)
	}
	scan()
	for {
		select {
		case <-tick.C:
			s, err := panel("state")
			if err != nil {
				continue
			}
			if focus := focusedPCM(); focus != "" && focus != path {
				last = s
				selectPCM(focus)
				continue
			}
			if s == last {
				continue
			}
			last = s
			writePhone(s)
		case line, ok := <-lines:
			if !ok {
				log.Fatal("BlueALSA monitor stopped")
			}
			f := strings.Fields(line)
			if len(f) < 2 {
				continue
			}
			if f[0] == "ServiceRunning" {
				scan()
				continue
			}
			if f[0] == "ServiceStopped" {
				path = ""
				continue
			}
			if !isSink(f[1]) {
				continue
			}
			if f[0] == "PCMRemoved" && f[1] == path {
				scan()
				continue
			}
			focus := focusedPCM()
			if focus == "" {
				started := len(f) == 4 && f[2] == "Running" && f[3] == "true"
				if started || f[0] == "PCMAdded" && path == "" {
					focus = f[1]
				}
			}
			if focus != "" && focus != path {
				selectPCM(focus)
				continue
			}
			if len(f) != 4 || f[0] != "PropertyChanged" || f[2] != "Volume" || f[1] != path {
				continue
			}
			word, err := strconv.ParseUint(f[3], 0, 16)
			if err != nil {
				continue
			}
			v := int(word>>8) & 127
			if word&0x8080 == 0x8080 {
				v = 0
			}
			if time.Since(sentAt) < 600*time.Millisecond && lastSent >= 0 && absDiff(v, lastSent) <= 4 {
				continue
			}
			s, err := panel(fmt.Sprintf("volume-scale %d 127", v))
			if err != nil {
				continue
			}
			last = s
			lastSent = -1
			log.Printf("phone volume %d -> panel %d (muted %t)", v, s.Level, s.MediaMuted)
		}
	}
}

func absDiff(a, b int) int {
	if a > b {
		return a - b
	}
	return b - a
}
