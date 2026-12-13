// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"golang.org/x/crypto/pbkdf2"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"
)

func btName() string {
	if sharedVoiceBoard() {
		if name := read(filepath.Join(configDir, "bluetooth.name")); validName(name) {
			return name
		}
		return s1DefaultReceiverName()
	}
	for _, path := range []string{"/run/sl1-web/bt-name", "/etc/sl1/bluetooth-name", "/data/misc/bluetooth_name.txt"} {
		s := read(path)
		if strings.HasPrefix(s, "1XiaoYan-") {
			s = s[1:]
		}
		if validName(s) {
			return s
		}
	}
	return model
}

func setS1BluetoothName(name string) error {
	previous := btName()
	if name == previous {
		return nil
	}
	if err := saveSetting("bluetooth.name", []byte(name+"\n")); err != nil {
		return err
	}
	if exists("/sys/class/bluetooth/hci0") {
		if _, err := command(4, "bluetoothctl", "system-alias", name); err != nil {
			return errors.Join(err, saveSetting("bluetooth.name", []byte(previous+"\n")))
		}
	}
	return nil
}
func validName(s string) bool {
	return len(s) > 0 && len(s) <= 48 && !strings.ContainsFunc(s, unicode.IsControl)
}
func bluetoothDetail() map[string]any {
	text, _ := command(3, "hciconfig", "hci0", "name")
	address := read("/sys/class/bluetooth/hci0/address")
	name := ""
	for _, line := range strings.Split(text, "\n") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(line), "BD Address: "); ok && len(v) >= 17 {
			address = v[:17]
		}
		if v, ok := strings.CutPrefix(strings.TrimSpace(line), "Name: "); ok {
			name = strings.Trim(v, "'")
		}
	}
	return map[string]any{"name": name, "saved": btName(), "address": address}
}
func radioState() map[string]string {
	out, _ := command(2, "iw", "dev", "wlan0", "link")
	m := map[string]string{}
	for _, line := range strings.Split(out, "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(line), ":")
		if ok {
			m[k] = strings.TrimSpace(v)
		}
	}
	return m
}
func previousBootLog() (string, error) {
	var log strings.Builder
	// Read the crash record first in case the console is flooded with warnings.
	for _, pattern := range []string{"dmesg-ramoops-*", "console-ramoops-*"} {
		paths, _ := filepath.Glob("/sys/fs/pstore/" + pattern)
		for _, path := range paths {
			if log.Len() >= 256<<10 {
				return log.String(), nil
			}
			file, err := os.Open(path)
			if err != nil {
				return "", err
			}
			log.WriteString("[" + filepath.Base(path) + "]\n")
			_, err = io.Copy(&log, io.LimitReader(file, 256<<10-int64(log.Len())))
			file.Close()
			if err != nil {
				return "", err
			}
			log.WriteByte('\n')
		}
	}
	return log.String(), nil
}

func diagnostics(which string) (string, error) {
	switch which {
	case "previous":
		if model == "CMCC-S1" {
			return previousBootLog()
		}
	case "log":
		s, e := command(3, "dmesg")
		lines := strings.Split(s, "\n")
		if len(lines) > 300 {
			lines = lines[len(lines)-300:]
		}
		return strings.Join(lines, "\n"), e
	case "procs":
		return command(2, "ps", "-o", "pid,comm")
	case "sysinfo":
		return read("/proc/partitions") + "\n\n" + read("/proc/mounts") + "\n\n" + read("/proc/modules"), nil
	}
	return "", errors.New("unknown diagnostic")
}

// Send network credentials over wpa_supplicant's local control socket. The
// control socket keeps credentials out of process arguments.
func openWPA() (*net.UnixConn, error) {
	path := "/run/sl1-web/wpa-" + randomID()
	c, e := net.DialUnix("unixgram", &net.UnixAddr{Name: path, Net: "unixgram"}, &net.UnixAddr{Name: "/run/wpa_supplicant/wlan0", Net: "unixgram"})
	if e != nil {
		os.Remove(path)
	}
	return c, e
}

func wpa(cmd string) (string, error) {
	c, e := openWPA()
	if e != nil {
		return "", e
	}
	defer os.Remove(c.LocalAddr().String())
	defer c.Close()
	c.SetDeadline(time.Now().Add(2 * time.Second))
	if _, e = c.Write([]byte(cmd)); e != nil {
		return "", e
	}
	b := make([]byte, 4096)
	n, e := c.Read(b)
	if e != nil {
		return "", e
	}
	s := strings.TrimSpace(string(b[:n]))
	if strings.HasPrefix(s, "FAIL") {
		return "", errors.New("Wi-Fi request rejected")
	}
	return s, nil
}
func checkProfile(ssid, pass string) error {
	if len(ssid) == 0 || len(ssid) > 32 || len(pass) < 8 || len(pass) > 64 || strings.ContainsFunc(pass, unicode.IsControl) {
		return errors.New("invalid network name or WPA2 passphrase")
	}
	if len(pass) == 64 {
		if _, err := hex.DecodeString(pass); err != nil {
			return errors.New("invalid WPA2 key")
		}
	}
	return nil
}
func joinWifi(ssid, pass string) error {
	if err := checkProfile(ssid, pass); err != nil {
		return err
	}
	if storageUnavailable {
		return errors.New("USRDATA settings unavailable")
	}
	psk := pass
	if len(pass) < 64 {
		psk = hex.EncodeToString(pbkdf2.Key([]byte(pass), []byte(ssid), 4096, 32, sha1.New))
	}
	before, _ := wpa("STATUS")
	old := fields(before)["id"]
	if old == "" {
		old, _ = stationProfile()
	}
	newID, e := wpa("ADD_NETWORK")
	if e != nil {
		return e
	}
	if _, e = strconv.Atoi(newID); e != nil {
		return errors.New("invalid network id")
	}
	success := false
	dhcpStarted := false
	defer func() {
		if !success {
			wpa("REMOVE_NETWORK " + newID)
			if _, e := strconv.Atoi(old); e == nil {
				wpa("SELECT_NETWORK " + old)
				if dhcpStarted {
					command(12, "/opt/sl1-web/dhcp-client", "renew")
				}
			} else if dhcpStarted {
				command(3, "/opt/sl1-web/dhcp-client", "stop")
			}
		}
	}()
	// Use the same network fields for the first association and every boot.
	// A hidden AP only responds to a probe directed at its SSID.
	network := []string{
		"ssid=" + hex.EncodeToString([]byte(ssid)),
		"scan_ssid=1",
		"key_mgmt=WPA-PSK",
		"psk=" + psk,
	}
	for _, field := range network {
		if _, e = wpa("SET_NETWORK " + newID + " " + strings.Replace(field, "=", " ", 1)); e != nil {
			return e
		}
	}
	if _, e = wpa("SELECT_NETWORK " + newID); e != nil {
		return e
	}
	for i := 0; i < 18; i++ {
		time.Sleep(time.Second)
		out, _ := wpa("STATUS")
		s := fields(out)
		if s["id"] != newID || s["wpa_state"] != "COMPLETED" {
			continue
		}
		dhcpStarted = true
		if _, e = command(12, "/opt/sl1-web/dhcp-client", "renew"); e != nil {
			return errors.New("no Wi-Fi DHCP lease")
		}
		profile := "ctrl_interface=/run/wpa_supplicant\nnetwork={\n " + strings.Join(network, "\n ") + "\n}\n"
		if e = saveSetting("wpa.conf", []byte(profile)); e != nil {
			return e
		}
		success = true
		// The saved profile is also the only one available after reboot.
		if old != newID {
			if _, err := strconv.Atoi(old); err == nil {
				wpa("REMOVE_NETWORK " + old)
			}
		}

		return nil
	}
	return errors.New("association failed; previous profile restored")
}

func forgetWifi(id string) error {
	if _, err := wpa("DISABLE_NETWORK " + id); err != nil {
		return err
	}
	if err := saveSetting("wpa.conf", []byte("ctrl_interface=/run/wpa_supplicant\n")); err != nil {
		wpa("SELECT_NETWORK " + id)
		return err
	}
	_, err := wpa("REMOVE_NETWORK " + id)
	_, stopErr := command(3, "/opt/sl1-web/dhcp-client", "stop")
	return errors.Join(err, stopErr)
}

// These live diagnostic files are also available on the serial console.
var deviceFiles = []string{
	"/proc/version", "/proc/uptime", "/proc/meminfo", "/proc/loadavg", "/proc/partitions",
	"/proc/asound/cards", "/proc/asound/pcm", "/proc/net/dev",
	"/sys/class/net/usb0/operstate", "/sys/class/net/wlan0/operstate",
	"/sys/class/leds/red/brightness", "/sys/class/leds/green/brightness", "/sys/class/leds/blue/brightness",
}

func deviceFile(path string) (any, error) {
	files := []string{}
	for _, f := range deviceFiles {
		if !exists(f) {
			continue
		}
		if path == f {
			b, e := os.ReadFile(f)
			return string(b), e
		}
		files = append(files, f)
	}
	if path == "" {
		return files, nil
	}
	return nil, errors.New("unavailable file")
}

// Prefer the current station profile. The next entry can still be shown while
// the radio is off. LIST_NETWORKS does not contain the passphrase.
func stationProfile() (string, string) {
	table, err := wpa("LIST_NETWORKS")
	if err != nil {
		return "", ""
	}
	var id, name string
	for _, line := range strings.Split(table, "\n") {
		f := strings.Split(line, "\t")
		if len(f) != 4 {
			continue
		}
		if _, err := strconv.ParseUint(f[0], 10, 32); err != nil {
			continue
		}
		if strings.Contains(f[3], "[CURRENT]") {
			return f[0], f[1]
		}
		if id == "" {
			id, name = f[0], f[1]
		}
	}
	return id, name
}

func wlanSwitchPath() string {
	// Select phy0's WLAN switch; the same SoC also exposes Bluetooth here.
	paths, _ := filepath.Glob("/sys/class/ieee80211/phy*/rfkill*/type")
	for _, path := range paths {
		if read(path) == "wlan" {
			return filepath.Join(filepath.Dir(path), "soft")
		}
	}
	return ""
}

func stationDetails() map[string]any {
	link := radioState()
	_, saved := stationProfile()
	mac := ""
	interfaceUp := false
	ipv4, ipv6 := []string{}, []string{}
	if iface, err := net.InterfaceByName("wlan0"); err == nil {
		mac = strings.ToUpper(iface.HardwareAddr.String())
		interfaceUp = iface.Flags&net.FlagUp != 0
		addrs, _ := iface.Addrs()
		for _, addr := range addrs {
			ip, _, err := net.ParseCIDR(addr.String())
			if err != nil {
				continue
			}
			if ip.To4() != nil {
				ipv4 = append(ipv4, addr.String())
			} else {
				ipv6 = append(ipv6, addr.String())
			}
		}
	}
	soft := read(wlanSwitchPath())
	controllable := soft == "0" || soft == "1"
	enabled := soft == "0" || !controllable && interfaceUp
	return map[string]any{"link": link, "saved": saved, "mac": mac, "ipv4": ipv4, "ipv6": ipv6, "controllable": controllable, "enabled": enabled}
}

func setStationRadio(on bool) error {
	path := wlanSwitchPath()
	if path == "" {
		return errors.New("wireless switch unavailable")
	}
	value := "1"
	if on {
		value = "0"
	}
	if read(path) == value {
		return nil
	}
	if err := os.WriteFile(path, []byte(value+"\n"), 0600); err != nil {
		return err
	}
	if read(path) != value {
		return errors.New("wireless switch did not change")
	}
	return nil
}
