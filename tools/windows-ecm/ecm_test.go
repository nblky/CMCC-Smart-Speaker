// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"bytes"
	"encoding/binary"
	"testing"
)

func TestDeviceSelection(t *testing.T) {
	const instance = `USB\VID_1D6B&PID_0104&MI_00\1`
	const ecm = `USB\Class_02&SubClass_06&Prot_00`
	for _, tc := range []struct {
		id, model, class string
		want             bool
	}{
		{instance, "CMCC-S1", ecm, true},
		{instance, "MINI-S1", ecm, true},
		{instance, "CMCC SL1 custom Linux console", `USB\Class_02&SubClass_02`, false},
		{instance, "CMCC-S1", `USB\Class_02&SubClass_0D`, false},
		{instance, "Other gadget", ecm, false},
		{`USB\VID_1D6B&PID_0104&MI_02\1`, "MINI-S1", ecm, false},
		{`USB\VID_1D6B&PID_0104\1`, "CMCC-S1", ecm, false},
		{`USB\VID_1D6B&PID_0105&MI_00\1`, "MINI-S1", ecm, false},
	} {
		if matchesECM(tc.id, tc.model, []string{tc.class}) != tc.want {
			t.Errorf("wrong match: %+v", tc)
		}
	}
}

func TestCompositeECM(t *testing.T) {
	// f_ecm control and data, followed by an unrelated ACM endpoint.
	d := []byte{
		9, 2, 0, 0, 4, 1, 0, 128, 1,
		8, 11, 0, 2, 2, 6, 0, 5,
		9, 4, 0, 0, 1, 2, 6, 0, 0,
		5, 0x24, 6, 0, 1,
		13, 0x24, 15, 7, 0, 0, 0, 0, 0xea, 5, 0, 0, 0,
		7, 5, 0x81, 3, 16, 0, 9,
		9, 4, 1, 0, 0, 10, 0, 0, 0,
		9, 4, 1, 1, 2, 10, 0, 0, 0,
		7, 5, 0x82, 2, 0, 2, 0,
		7, 5, 0x03, 2, 0, 2, 0,
		9, 4, 3, 0, 2, 10, 0, 0, 0,
		7, 5, 0x84, 2, 0, 2, 0,
	}
	binary.LittleEndian.PutUint16(d[2:], uint16(len(d)))
	got, err := parseConfig(d)
	if err != nil || got != (ecmConfig{7, 0x82, 3}) {
		t.Fatalf("%+v %v", got, err)
	}
	for i := range d {
		if _, err := parseConfig(d[:i]); err == nil {
			t.Fatalf("truncation at %d", i)
		}
	}
	d[23] = 13
	if _, err := parseConfig(d); err == nil {
		t.Fatal("accepted NCM")
	}
	d[23] = 6
	d[26] = 0
	if _, err := parseConfig(d); err == nil {
		t.Fatal("accepted zero-length descriptor")
	}
	str := []byte{26, 3}
	for _, b := range []byte("02abcdEFe123") {
		str = append(str, b, 0)
	}
	if addr, err := parseMAC(str); err != nil || addr != (mac{2, 171, 205, 239, 225, 35}) {
		t.Fatal(addr, err)
	}
	str[4] = '1'
	if _, err := parseMAC(str); err == nil {
		t.Fatal("accepted multicast address")
	}
}

func TestARP(t *testing.T) {
	local, remote := mac{2, 1, 2, 3, 4, 5}, mac{6, 7, 8, 9, 10, 11}
	probe := arpFrame(local, mac{})
	if mac(probe) != broadcast || [4]byte(probe[38:]) != device || probe[21] != 1 {
		t.Fatal("invalid ARP probe")
	}
	for _, target := range []mac{{}, local} {
		frame := arpFrame(remote, target)
		copy(frame[28:], device[:])
		copy(frame[38:], host[:])
		peer, request := arpSender(frame, local)
		if peer != remote || request != (target == mac{}) {
			t.Fatal("ARP sender", peer, request)
		}
		frame[31]++
		if peer, _ := arpSender(frame, local); peer.valid() {
			t.Fatal("learned wrong peer")
		}
	}
}

func TestIPv4(t *testing.T) {
	local, remote := mac{2, 1, 2, 3, 4, 5}, mac{6, 7, 8, 9, 10, 11}
	for _, size := range []int{20, 46, 498, 1010, 1500} {
		ip := make([]byte, size)
		ip[0] = 0x45
		binary.BigEndian.PutUint16(ip[2:], uint16(size))
		copy(ip[12:], host[:])
		copy(ip[16:], device[:])
		frame := encapsulate(ip, local, remote)
		if len(frame) != max(size+14, 60) || mac(frame) != remote || !bytes.Equal(frame[14:14+size], ip) {
			t.Fatal(size)
		}
		copy(frame, local[:])
		copy(frame[6:], remote[:])
		copy(frame[26:], device[:])
		copy(frame[30:], host[:])
		if packet := decapsulate(frame, local, remote); len(packet) != size {
			t.Fatal("unexpected padded size", len(packet))
		}
		frame[33]++
		if decapsulate(frame, local, remote) != nil {
			t.Fatal("forwarded packet to another host")
		}
		if encapsulate(ip[:size-1], local, remote) != nil {
			t.Fatal("accepted truncated packet")
		}
	}
}

func TestWebReply(t *testing.T) {
	// The speaker's first payload can arrive well after link setup. Include IP
	// and TCP options so neither header can be assumed to be 20 bytes long.
	for _, tc := range []struct {
		name    string
		port    uint16
		flags   byte
		payload string
		want    bool
	}{
		{"handshake", 80, 0x12, "", false},
		{"reset", 80, 0x14, "error", false},
		{"ack", 80, 0x10, "", false},
		{"other service", 22, 0x18, "SSH-2.0", false},
		{"web", 80, 0x18, "HTTP/1.1 200 OK\r\n", true},
		{"response with FIN", 80, 0x11, "body", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			packet := make([]byte, 24+32)
			packet[0], packet[9] = 0x46, 6
			tcp := packet[24:]
			binary.BigEndian.PutUint16(tcp, tc.port)
			tcp[12], tcp[13] = 0x80, tc.flags
			packet = append(packet, tc.payload...)
			if isWebReply(packet) != tc.want {
				t.Fatal("unexpected Web status")
			}
			packet[7] = 1
			if isWebReply(packet) {
				t.Fatal("accepted a later IP fragment")
			}
			packet[7] = 0
			for n := 0; n <= 56; n++ {
				if isWebReply(packet[:n]) {
					t.Fatalf("accepted header without payload, length %d", n)
				}
			}
		})
	}
}
