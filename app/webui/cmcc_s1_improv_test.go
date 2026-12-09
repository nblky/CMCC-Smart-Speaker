// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"bytes"
	"slices"
	"testing"

	"github.com/godbus/dbus/v5"
)

func TestImprovWiFiPacketAcrossGATTWrites(t *testing.T) {
	ssid, password := "CMCC Test", "example-passphrase"
	payload := append([]byte{byte(len(ssid))}, ssid...)
	payload = append(payload, byte(len(password)))
	payload = append(payload, password...)
	message := append([]byte{improvWiFiCommand, byte(len(payload))}, payload...)
	message = append(message, improvChecksum(message))

	for _, offsets := range [][]int{{0, 0, 0}, {0, 13, 24}} {
		var packet improvPacket
		peer := dbus.ObjectPath("/org/bluez/hci0/dev_test")
		for i, chunk := range [][]byte{message[:13], message[13:24], message[24:]} {
			data, err := packet.append(peer, offsets[i], chunk)
			if err != nil {
				t.Fatal(err)
			}
			if i < 2 && data != nil {
				t.Fatal("accepted an incomplete Improv write")
			}
			if i == 2 {
				if !slices.Equal(data, message) {
					t.Fatal("fragmented packet did not reassemble")
				}
				name, pass, err := improvWiFiCredentials(data[2 : len(data)-1])
				if err != nil || name != ssid || pass != password {
					t.Fatal("Wi-Fi credentials did not round trip")
				}
			}
		}
	}
}

func TestImprovRejectsBadChecksumsAndMixedPeers(t *testing.T) {
	first, second := dbus.ObjectPath("/a"), dbus.ObjectPath("/b")
	var packet improvPacket
	if _, err := packet.append(first, 0, []byte{1, 0, 2}); err == nil {
		t.Fatal("accepted a bad checksum")
	}
	if _, err := packet.append(first, 0, []byte{1, 10, 2}); err != nil {
		t.Fatal(err)
	}
	if _, err := packet.append(second, 3, []byte{0, 0, 0}); err == nil {
		t.Fatal("accepted a write continuing another peer's packet")
	}
	if _, _, err := improvWiFiCredentials([]byte{2, 'a', 'b', 12, 'x'}); err == nil {
		t.Fatal("accepted the wrong password length")
	}
	serviceData := improvServiceData(improvAuthorized)
	if value, _ := serviceData[improvDataUUID].Value().([]byte); !bytes.Equal(value, []byte{2, 0, 0, 0, 0, 0}) {
		t.Fatalf("invalid Improv advertisement: %x", value)
	}
}
