// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"context"
	"math"
	"time"

	"github.com/godbus/dbus/v5"
)

func s1AirPlayPercent(db float64) int {
	if db <= -30 {
		return 0
	}
	return max(1, int(math.Round((db+30)*100/30)))
}

func followS1AirPlayVolume() {
	const path = "/org/gnome/ShairportSync"
	const unset = -1
	lastSender, sent := unset, unset
	var lastClient string
	var revision uint64
	var awaiting time.Time
	ticker := time.NewTicker(150 * time.Millisecond)
	defer ticker.Stop()
	for now := range ticker.C {
		bus, err := dbus.SystemBus()
		if err != nil {
			continue
		}
		receiver := bus.Object(airplayBus, path)
		ctx, cancel := context.WithTimeout(context.Background(), 430*time.Millisecond)
		var props map[string]dbus.Variant
		err = receiver.CallWithContext(ctx, "org.freedesktop.DBus.Properties.GetAll", 0, remoteControl).Store(&props)
		cancel()
		state, _ := props["PlayerState"].Value().(string)
		volume, valid := props["AirplayVolume"].Value().(float64)
		client, _ := props["Client"].Value().(string)
		if err != nil || (state != "Playing" && state != "Paused") || !valid || !isS1AirPlayVolume(volume) {
			lastSender, sent = unset, unset
			awaiting = time.Time{}
			continue
		}
		local, currentRevision := s1Snapshot()
		if client != lastClient || lastSender == unset {
			lastClient = client
			lastSender, sent = unset, unset
			revision = currentRevision
			awaiting = time.Time{}
		}
		sender := s1AirPlayPercent(volume)
		if currentRevision != revision {
			sent = local.audiblePercent()
			if sent == sender {
				revision, lastSender, awaiting = currentRevision, sender, time.Time{}
				continue
			}
			target := -144.0
			if sent > 0 {
				target = -30.0 + 0.3*float64(sent)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 3200*time.Millisecond)
			err := receiver.CallWithContext(ctx, remoteControl+".SetAirplayVolume", 0, target).Err
			cancel()
			if err == nil {
				revision = currentRevision
				awaiting = time.Now().Add(500 * time.Millisecond)
			} else {
				// Some classic senders expose no reverse volume channel.
				revision, lastSender = currentRevision, sender
				awaiting = time.Time{}
			}
			continue
		}
		if !awaiting.IsZero() {
			if sender == sent {
				lastSender, awaiting = sender, time.Time{}
			} else if now.Before(awaiting) {
				continue
			} else {
				// Discard any old value the sender retained after our update.
				lastSender, awaiting = sender, time.Time{}
			}
		}
		if sender == lastSender {
			continue
		}
		if sender != local.audiblePercent() {
			if err := changeS1Audio("volume-percent", sender, &currentRevision); err != nil {
				continue
			}
			currentRevision++
		}
		revision = currentRevision
		lastSender = sender
	}
}

func isS1AirPlayVolume(volume float64) bool {
	return !math.IsNaN(volume) && !math.IsInf(volume, 0) && volume <= 0
}
