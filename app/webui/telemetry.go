// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"
)

// Read the BlueZ object manager in one request, including trusted phones
// that have disconnected. Cached scan results alone do not imply pairing.
func pairedPhones() ([]map[string]any, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	conn, err := dbus.SystemBus()
	if err != nil {
		return nil, err
	}
	var objects map[dbus.ObjectPath]map[string]map[string]dbus.Variant
	err = conn.Object("org.bluez", "/").CallWithContext(ctx, "org.freedesktop.DBus.ObjectManager.GetManagedObjects", 0).Store(&objects)
	if err != nil {
		return nil, err
	}
	devices := []map[string]any{}
	for _, interfaces := range objects {
		d := interfaces["org.bluez.Device1"]
		if d["Adapter"].Value() != adapterPath || d["Paired"].Value() != true {
			continue
		}
		address, _ := d["Address"].Value().(string)
		name, _ := d["Alias"].Value().(string)
		devices = append(devices, map[string]any{"name": name, "address": address, "connected": d["Connected"].Value() == true})
	}
	sort.Slice(devices, func(i, j int) bool { return devices[i]["address"].(string) < devices[j]["address"].(string) })
	return devices, nil
}

var btAddress = regexp.MustCompile(`(?i)^([a-f0-9]{2}:){5}[a-f0-9]{2}$`)

func forgetPhone(address string) error {
	if !btAddress.MatchString(address) {
		return errors.New("invalid Bluetooth address")
	}
	devices, err := pairedPhones()
	if err != nil {
		return err
	}
	for _, d := range devices {
		if !strings.EqualFold(d["address"].(string), address) {
			continue
		}
		conn, err := dbus.SystemBus()
		if err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		path := dbus.ObjectPath(string(adapterPath) + "/dev_" + strings.ReplaceAll(strings.ToUpper(address), ":", "_"))
		if model == "CMCC-S1" {
			pairing.Lock()
			defer pairing.Unlock()
		}
		err = conn.Object("org.bluez", adapterPath).CallWithContext(ctx, "org.bluez.Adapter1.RemoveDevice", 0, path).Err
		if err == nil && model == "CMCC-S1" && len(devices) == 1 {
			pairing.rearmS1 = true
		}
		return err
	}
	return errors.New("device is not paired")
}

func readNumber(path string) any {
	v, err := strconv.ParseInt(read(path), 10, 64)
	if err != nil {
		return nil
	}
	return v
}
func telemetry() map[string]any {
	cpu := strings.Fields(strings.SplitN(read("/proc/stat"), "\n", 2)[0])
	ticks := []int64{}
	if len(cpu) >= 8 {
		for _, s := range cpu[1:8] {
			v, _ := strconv.ParseInt(s, 10, 64)
			ticks = append(ticks, v)
		}
	}
	freq := []any{}
	cpus, _ := filepath.Glob("/sys/devices/system/cpu/cpu[0-9]*")
	for _, dir := range cpus {
		current := readNumber(dir + "/cpufreq/cpuinfo_cur_freq")
		if current == nil {
			current = readNumber(dir + "/cpufreq/scaling_cur_freq")
		}
		freq = append(freq, current)
	}
	policy := "/sys/devices/system/cpu/cpu0/cpufreq/"
	maxFile := "cpuinfo_max_freq"
	if model == miniModel || model == "CMCC-S1" {
		maxFile = "scaling_max_freq"
	}
	load := []float64{}
	for _, s := range strings.Fields(read("/proc/loadavg")) {
		v, err := strconv.ParseFloat(s, 64)
		if err != nil || len(load) == 3 {
			break
		}
		load = append(load, v)
	}
	mem := map[string]int64{}
	for _, line := range strings.Split(read("/proc/meminfo"), "\n") {
		f := strings.Fields(line)
		if len(f) > 1 {
			n, _ := strconv.ParseInt(f[1], 10, 64)
			mem[f[0]] = n
		}
	}
	temps := []map[string]any{}
	zones, _ := filepath.Glob("/sys/class/thermal/thermal_zone*")
	for _, z := range zones {
		if v, ok := readNumber(z + "/temp").(int64); ok {
			temps = append(temps, map[string]any{"name": read(z + "/type"), "c": float64(v) / 1000})
		}
	}
	rails := []map[string]any{}
	if sharedLightBoard() {
		hwmons, _ := filepath.Glob("/sys/class/hwmon/hwmon*")
		for _, hwmon := range hwmons {
			for _, kind := range []string{"temp", "in"} {
				if kind == "temp" && len(zones) != 0 {
					continue
				}
				paths, _ := filepath.Glob(filepath.Join(hwmon, kind+"[0-9]*_input"))
				for _, path := range paths {
					v, ok := readNumber(path).(int64)
					if !ok {
						continue
					}
					name := read(strings.TrimSuffix(path, "_input") + "_label")
					if name == "" {
						name = read(filepath.Join(hwmon, "name")) + " " + filepath.Base(strings.TrimSuffix(path, "_input"))
					}
					if kind == "temp" {
						temps = append(temps, map[string]any{"name": name, "c": float64(v) / 1000})
					} else {
						rails = append(rails, map[string]any{"name": name, "mv": v})
					}
				}
			}
		}
	}
	if model == "CMCC-SL1" {
		regulators, _ := filepath.Glob("/sys/class/regulator/regulator.*")
		for _, regulator := range regulators {
			if name := read(regulator + "/name"); name == "sl1-speaker-5v" {
				if uv, ok := readNumber(regulator + "/microvolts").(int64); ok && uv > 0 {
					rails = append(rails, map[string]any{"name": name, "mv": float64(uv) / 1000, "source": "nominal"})
				}
			}
		}
		supplies, _ := filepath.Glob("/sys/class/power_supply/*")
		for _, supply := range supplies {
			kind := read(supply + "/type")
			if kind == "Mains" || kind == "USB" || strings.HasPrefix(kind, "USB_") {
				if uv, ok := readNumber(supply + "/voltage_now").(int64); ok {
					rails = append(rails, map[string]any{"name": filepath.Base(supply), "mv": float64(uv) / 1000, "source": "input"})
				}
			}
		}
	}
	processor := map[string]any{"jiffies": ticks, "freq_khz": freq, "max_khz": readNumber(policy + maxFile), "governor": read(policy + "scaling_governor")}
	metrics := map[string]any{"time": time.Now().Unix(), "load": load, "cpu": processor,
		"mem": map[string]any{"total_kb": mem["MemTotal:"], "available_kb": mem["MemAvailable:"]}, "temps": temps, "rails": rails,
		"net": map[string]any{"rx_bytes": readNumber("/sys/class/net/usb0/statistics/rx_bytes"), "tx_bytes": readNumber("/sys/class/net/usb0/statistics/tx_bytes")}}
	if model == "CMCC-S1" {
		processor["hardware_max_khz"] = readNumber(policy + "cpuinfo_max_freq")
		processor["rate_limit_us"] = readNumber(policy + "schedutil/rate_limit_us")
		processor["transitions"] = readNumber(policy + "stats/total_trans")
		metrics["reset_reason"] = read("/sys/firmware/cmcc_reset_reason")
	}
	return metrics
}

func diagnosticDirectory(dir string) []map[string]any {
	rows := []map[string]any{}
	seen := map[string]bool{}
	for _, name := range deviceFiles {
		if !strings.HasPrefix(name, dir) || !exists(name) {
			continue
		}
		relative := strings.TrimPrefix(name, dir)
		if relative == "" {
			continue
		}
		first, _, folder := strings.Cut(relative, "/")
		if seen[first] {
			continue
		}
		seen[first] = true
		kind := "file"
		if folder {
			kind = "dir"
		}
		info, err := os.Stat(dir + first)
		if err == nil {
			rows = append(rows, map[string]any{"name": first, "type": kind, "mtime": info.ModTime().Unix(), "size": info.Size()})
		}
	}
	return rows
}
