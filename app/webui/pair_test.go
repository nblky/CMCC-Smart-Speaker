// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"testing"

	"github.com/godbus/dbus/v5"
)

func TestAuthorizeAdvancedAudio(t *testing.T) {
	const uuid = "0000110d-0000-1000-8000-00805f9b34fb"
	device := dbus.ObjectPath("/org/bluez/hci0/dev_00_11_22_33_44_55")
	agent := pairAgent{owner: ":1.42", accepted: device}
	if err := agent.AuthorizeService(":1.42", device, uuid); err != nil {
		t.Fatalf("confirmed device could not open A2DP: %v", err)
	}
	if err := agent.AuthorizeService(":1.43", device, uuid); err == nil {
		t.Fatal("A2DP authorization accepted a sender other than BlueZ")
	}
}

func TestBluetoothFocusFollowsOutput(t *testing.T) {
	const first dbus.ObjectPath = "/org/bluez/hci0/dev_00_11_22_33_44_55"
	const second dbus.ObjectPath = "/org/bluez/hci0/dev_00_11_22_33_44_66"
	const firstPCM dbus.ObjectPath = "/org/bluealsa/hci0/dev_00_11_22_33_44_55/a2dpsnk/source"
	const secondPCM dbus.ObjectPath = "/org/bluealsa/hci0/dev_00_11_22_33_44_66/a2dpsnk/source"
	objects := bluetoothObjects{
		first:               {"org.bluez.MediaControl1": {"Connected": dbus.MakeVariant(true), "Player": dbus.MakeVariant(first + "/player0")}},
		second:              {"org.bluez.MediaControl1": {"Connected": dbus.MakeVariant(true), "Player": dbus.MakeVariant(second + "/player2")}},
		first + "/player0":  {"org.bluez.MediaPlayer1": {"Status": dbus.MakeVariant("playing")}},
		second + "/player2": {"org.bluez.MediaPlayer1": {"Status": dbus.MakeVariant("playing")}},
		firstPCM:            {cmccBlueALSAPCM: {"Device": dbus.MakeVariant(first), "Running": dbus.MakeVariant(true)}},
		secondPCM:           {cmccBlueALSAPCM: {"Device": dbus.MakeVariant(second), "Running": dbus.MakeVariant(true)}},
	}
	check := func(wantPCM, wantPlayer dbus.ObjectPath, wantState string) {
		t.Helper()
		pcm := selectBluetoothPCM(objects, firstPCM, second)
		r, player := selectBluetoothPlayer(objects, second)
		if pcm.path != wantPCM || player != wantPlayer || r.State != wantState {
			t.Fatalf("selected PCM %s, player %s, state %s", pcm.path, player, r.State)
		}
	}
	check(secondPCM, second+"/player2", "playing")
	objects[second+"/player2"]["org.bluez.MediaPlayer1"]["Status"] = dbus.MakeVariant("paused")
	objects[secondPCM][cmccBlueALSAPCM]["Running"] = dbus.MakeVariant(false)
	check(secondPCM, second+"/player2", "paused")
	objects[first+"/player0"]["org.bluez.MediaPlayer1"]["Status"] = dbus.MakeVariant("paused")
	objects[firstPCM][cmccBlueALSAPCM]["Running"] = dbus.MakeVariant(false)
	check(secondPCM, second+"/player2", "paused")
	delete(objects[second]["org.bluez.MediaControl1"], "Player")
	check(secondPCM, second, "paused")
	objects[second+"/fd1"] = map[string]map[string]dbus.Variant{
		"org.bluez.MediaTransport1": {"Device": dbus.MakeVariant(second), "State": dbus.MakeVariant("active")},
	}
	check(secondPCM, second, "playing")
	// While the active phone negotiates AVRCP, don't resume the other phone.
	delete(objects[second], "org.bluez.MediaControl1")
	check(secondPCM, "", "ready")
	delete(objects, second)
	delete(objects, secondPCM)
	check(firstPCM, first+"/player0", "paused")
}
