// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"context"
	"log"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"
)

const s1BlueALSABus = "org.bluealsa"
const s1BlueALSAPCM = "org.bluealsa.PCM1"
const bluetoothFocusFile = "/run/sl1-bt/focus"

type bluetoothObjects = map[dbus.ObjectPath]map[string]map[string]dbus.Variant

type s1BluetoothPCM struct {
	path    dbus.ObjectPath
	props   map[string]dbus.Variant
	running bool
}

func s1BluetoothPlayback(ctx context.Context, bus *dbus.Conn, current dbus.ObjectPath) (s1BluetoothPCM, error) {
	var objects bluetoothObjects
	err := bus.Object(s1BlueALSABus, "/org/bluealsa").
		CallWithContext(ctx, "org.freedesktop.DBus.ObjectManager.GetManagedObjects", 0).Store(&objects)
	if err != nil {
		return s1BluetoothPCM{}, err
	}
	return selectBluetoothPCM(objects, current, dbus.ObjectPath(read(bluetoothFocusFile))), nil
}

func selectBluetoothPCM(objects bluetoothObjects, current, focus dbus.ObjectPath) s1BluetoothPCM {
	var selected s1BluetoothPCM
	for path, interfaces := range objects {
		props := interfaces[s1BlueALSAPCM]
		if props == nil || !strings.HasSuffix(string(path), "/a2dpsnk/source") {
			continue
		}
		running, _ := props["Running"].Value().(bool)
		if focus != "" && props["Device"].Value() == focus {
			return s1BluetoothPCM{path: path, props: props, running: running}
		}
		if selected.path == "" || running && !selected.running ||
			running == selected.running && (path == current || selected.path != current && path < selected.path) {
			selected = s1BluetoothPCM{path: path, props: props, running: running}
		}
	}
	return selected
}

func followS1BluetoothVolume() {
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
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 450*time.Millisecond)
		pcm, err := s1BluetoothPlayback(ctx, bus, path)
		cancel()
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
		local, currentRevision := s1Snapshot()
		softVolume, _ := pcm.props["SoftVolume"].Value().(bool)
		if pcm.path != path || revision != currentRevision || softVolume {
			target := (local.audiblePercent()*127 + 50) / 100
			obj := bus.Object(s1BlueALSABus, pcm.path)
			ctx, cancel := context.WithTimeout(context.Background(), 650*time.Millisecond)
			if softVolume {
				// BlueALSA can restore software volume from old pairings.
				err = obj.CallWithContext(ctx, setProperty, 0, s1BlueALSAPCM, "SoftVolume", dbus.MakeVariant(false)).Err
			}
			if err == nil && (target != volume || softVolume) {
				channels, _ := pcm.props["Channels"].Value().(byte)
				packed := uint16(target) << 8
				if channels != 1 {
					packed |= uint16(target)
				}
				err = obj.CallWithContext(ctx, setProperty, 0, s1BlueALSAPCM, "Volume", dbus.MakeVariant(packed)).Err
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
			if err := changeS1Audio("volume-percent", percent, &currentRevision); err != nil {
				continue
			}
			log.Printf("S1 Bluetooth volume: AVRCP %d, %d%%", volume, percent)
			currentRevision++
		}
		lastVolume, revision = volume, currentRevision
	}
}
