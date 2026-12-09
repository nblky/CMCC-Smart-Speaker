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
