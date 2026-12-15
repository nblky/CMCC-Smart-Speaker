// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"context"
	_ "embed"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"
)

// The upstream file is stored verbatim. Serve its two scripts as same-origin
// resources to keep the device's CSP, and run the board adapter before start().
//
//go:embed lidar/index.html
var lidarSource string

//go:embed assets/speaker-eq.css
var speakerEQStyle string

//go:embed assets/overview-player.css
var overviewPlayerStyle string

//go:embed assets/music.css
var musicStyle string

//go:embed assets/music.js
var musicScript string

var lidarPages = func() map[string]string {
	scripts := regexp.MustCompile("(?s)<script>(.*?)</script>")
	s := scripts.FindAllStringSubmatch(lidarSource, -1)
	if len(s) != 2 || !strings.HasSuffix(s[1][1], "\nstart();\n") {
		panic("unexpected lidar frontend")
	}
	page := strings.Replace(lidarSource, s[0][0], `<script src="/lidar-head.js"></script>`, 1)
	page = strings.Replace(page, s[1][0], `<script src="/lidar.js"></script><script src="/music.js"></script><script src="/wifi-result.js"></script><script src="/lidar-sl1.js"></script>`, 1)
	page = strings.Replace(page, "</style>", speakerEQStyle+"\n"+overviewPlayerStyle+"\n"+musicStyle+"\n</style>", 1)
	page = strings.ReplaceAll(page, `<title>Echo Plus</title>`, `<title>`+model+`</title>`)
	page = strings.ReplaceAll(page, `<h2 class="grad">lidar</h2>`, `<h2 class="grad">`+model+`</h2>`)
	page = strings.ReplaceAll(page, "169.254.7.2", usbAddress)
	page = strings.Replace(page, "a.tile:hover {", `a.tile:hover, #t-mic[aria-disabled="false"]:hover {`, 1)
	head := strings.Replace(s[0][1], "if (t !== 'light' && t !== 'dark')", "if (t == null) t = 'dark'; if (t !== 'light' && t !== 'dark')", 1)
	js := strings.TrimSuffix(s[1][1], "\nstart();\n")
	js = strings.NewReplacer("const RATE = 48000;", "const RATE = 44100;",
		// The overview adapter sets its own button availability from the active source.
		"['p-toggle', 'np-toggle', 'p-prev', 'p-next']", "['p-toggle', 'p-prev', 'p-next']",
		"$('eq-flat').hidden = !rows.has('dsp.bass')", "/* SL1 EQ availability comes from the panel. */",
		"for (const n of ['dsp.bass', 'dsp.mid', 'dsp.treble']) if (rows.has(n)) await rows.get(n).reset();", "await resetSpeakerTuning();",
		"API + '?upload&title='", "'/api/upload?title='",
		"xhr.upload.onprogress =", "xhr.setRequestHeader('X-SL1-Request', '1');\n    xhr.upload.onprogress =",
		"xhr.status !== 200", "xhr.status !== 201",
		"localStorage.getItem('theme') || 'auto'", "localStorage.getItem('theme') || 'dark'",
		"'lidar ' + (s.release || '')", "s.release || '"+model+" Linux'",
		"169.254.7.2", usbAddress).Replace(js)
	if model == "CMCC-S1" || model == "MINI-S1" {
		js = strings.NewReplacer(
			// The S1 voice API starts at the bottom microphone, so the top is 180°.
			"const a = (deg - 210) * Math.PI / 180;", "const a = (deg - 180) * Math.PI / 180;",
			"const d0 = b * 30 - 15 + BEAM_GAP / 2, d1 = b * 30 + 15 - BEAM_GAP / 2;",
			"const d0 = b * 30 + BEAM_GAP / 2, d1 = (b + 1) * 30 - BEAM_GAP / 2;",
			"b * 30 + '°' + (vals[b]", "b * 30 + '°–' + ((b + 1) * 30 % 360) + '°' + (vals[b]",
			`const off = ((i + 1 - wakeRing.led) % BEAMS + BEAMS) % BEAMS;
    const goal = !wakeRing.mode ? 0 : off === 0 ? peak : off === 1 || off === BEAMS - 1 ? peak / 5 : 0;`,
			`const goal = wakeRing.targets?.[i] ?? 0;`,
			"showVolume(v.percent,", "showVolume(v.muted ? 0 : v.percent,",
		).Replace(js)
	} else if model == "CMCC-SL1" {
		// The six-microphone array uses the calibrated front as zero.
		js = strings.Replace(js, "const a = (deg - 210) * Math.PI / 180;", "const a = deg * Math.PI / 180;", 1)
	}
	return map[string]string{"/": page, "/lidar-head.js": head, "/lidar.js": js, "/music.js": musicScript}
}()

func serveLidar(w http.ResponseWriter, r *http.Request) bool {
	if r.Method != "GET" {
		return false
	}
	if r.URL.Path == "/favicon.ico" {
		w.WriteHeader(http.StatusNoContent)
		return true
	}
	if page, ok := lidarPages[r.URL.Path]; ok {
		mime := "application/javascript; charset=utf-8"
		if r.URL.Path == "/" {
			mime = "text/html; charset=utf-8"
		}
		w.Header().Set("Content-Type", mime)
		_, _ = io.WriteString(w, page)
		return true
	}
	return false
}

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
	if model == "MINI-S1" || model == "CMCC-S1" {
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
