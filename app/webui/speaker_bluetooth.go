// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"context"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"
)

const cmccBlueALSABus = "org.bluealsa"
const cmccBlueALSAPCM = "org.bluealsa.PCM1"
const bluetoothFocusFile = "/run/cmcc-bt/focus"

type bluetoothObjects = map[dbus.ObjectPath]map[string]map[string]dbus.Variant

type cmccBluetoothPCM struct {
	path    dbus.ObjectPath
	props   map[string]dbus.Variant
	running bool
}

// Reuse the volume follower's PCM snapshot. Never launch a CLI or add a
// second polling loop just to show an optional negotiated codec.
var bluetoothFormat struct {
	sync.Mutex
	device dbus.ObjectPath
	codec  string
	rate   uint32
}

func rememberBluetoothFormat(pcm cmccBluetoothPCM) {
	bluetoothFormat.Lock()
	defer bluetoothFormat.Unlock()
	bluetoothFormat.device, _ = pcm.props["Device"].Value().(dbus.ObjectPath)
	bluetoothFormat.codec, _ = pcm.props["Codec"].Value().(string)
	bluetoothFormat.rate, _ = pcm.props["Sampling"].Value().(uint32)
}

func withBluetoothFormat(player receiver, path dbus.ObjectPath) receiver {
	bluetoothFormat.Lock()
	defer bluetoothFormat.Unlock()
	device := bluetoothFormat.device
	if device != "" && bluetoothFormat.codec != "" && player.State != "offline" &&
		(path == "" || path == device || strings.HasPrefix(string(path), string(device)+"/")) {
		player.Codec, player.SampleRate = bluetoothFormat.codec, bluetoothFormat.rate
	}
	return player
}

func cmccBluetoothPlayback(ctx context.Context, bus *dbus.Conn, current dbus.ObjectPath) (cmccBluetoothPCM, error) {
	var objects bluetoothObjects
	err := bus.Object(cmccBlueALSABus, "/org/bluealsa").
		CallWithContext(ctx, "org.freedesktop.DBus.ObjectManager.GetManagedObjects", 0).Store(&objects)
	if err != nil {
		return cmccBluetoothPCM{}, err
	}
	return selectBluetoothPCM(objects, current, dbus.ObjectPath(read(bluetoothFocusFile))), nil
}

func selectBluetoothPCM(objects bluetoothObjects, current, focus dbus.ObjectPath) cmccBluetoothPCM {
	var selected cmccBluetoothPCM
	for path, interfaces := range objects {
		props := interfaces[cmccBlueALSAPCM]
		if props == nil || !strings.HasSuffix(string(path), "/a2dpsnk/source") {
			continue
		}
		running, _ := props["Running"].Value().(bool)
		if focus != "" && props["Device"].Value() == focus {
			return cmccBluetoothPCM{path: path, props: props, running: running}
		}
		if selected.path == "" || running && !selected.running ||
			running == selected.running && (path == current || selected.path != current && path < selected.path) {
			selected = cmccBluetoothPCM{path: path, props: props, running: running}
		}
	}
	return selected
}

func followCMCCBluetoothVolume() {
	const setProperty = "org.freedesktop.DBus.Properties.Set"
	ticker := time.NewTicker(180 * time.Millisecond)
	defer ticker.Stop()
	var path dbus.ObjectPath
	var revision uint64
	var lastVolume, sentVolume int
	var sentAt time.Time
	for range ticker.C {
		bus, err := dbus.SystemBus()
		if err != nil {
			rememberBluetoothFormat(cmccBluetoothPCM{})
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 450*time.Millisecond)
		pcm, err := cmccBluetoothPlayback(ctx, bus, path)
		cancel()
		rememberBluetoothFormat(pcm)
		if err != nil {
			// Keep the last selection through a transient bus timeout.
			continue
		}
		word, valid := pcm.props["Volume"].Value().(uint16)
		if !valid {
			path = ""
			sentAt = time.Time{}
			continue
		}
		volume := int(word>>8) & 0x7f
		if word&0x8000 != 0 {
			volume = 0
		}
		local, currentRevision := cmccSnapshot()
		softVolume, _ := pcm.props["SoftVolume"].Value().(bool)
		if pcm.path != path || revision != currentRevision || softVolume {
			target := (local.audiblePercent()*127 + 50) / 100
			obj := bus.Object(cmccBlueALSABus, pcm.path)
			ctx, cancel := context.WithTimeout(context.Background(), 650*time.Millisecond)
			if softVolume {
				// BlueALSA can restore software volume from old pairings.
				err = obj.CallWithContext(ctx, setProperty, 0, cmccBlueALSAPCM, "SoftVolume", dbus.MakeVariant(false)).Err
			}
			if err == nil && (target != volume || softVolume) {
				channels, _ := pcm.props["Channels"].Value().(byte)
				packed := uint16(target) << 8
				if channels != 1 {
					packed |= uint16(target)
				}
				err = obj.CallWithContext(ctx, setProperty, 0, cmccBlueALSAPCM, "Volume", dbus.MakeVariant(packed)).Err
			}
			cancel()
			if err == nil {
				path, revision = pcm.path, currentRevision
				lastVolume, sentVolume = volume, target
				sentAt = time.Now()
			}
			continue
		}
		if !sentAt.IsZero() {
			// Some phones quantize an AVRCP update to their nearest volume step.
			if volume >= sentVolume-4 && volume <= sentVolume+4 {
				lastVolume, sentAt = volume, time.Time{}
				continue
			}
			if volume == lastVolume && time.Since(sentAt) < 500*time.Millisecond {
				continue
			}
			sentAt = time.Time{}
		}
		if volume == lastVolume {
			continue
		}
		percent := (volume*100 + 63) / 127
		if percent != local.audiblePercent() {
			if err := changeCMCCAudio("volume-percent", percent, &currentRevision, volumeOrigin{name: "bluetooth"}); err != nil {
				continue
			}
			log.Printf("CMCC Bluetooth volume: AVRCP %d, %d%%", volume, percent)
			currentRevision++
		}
		lastVolume, revision = volume, currentRevision
	}
}
