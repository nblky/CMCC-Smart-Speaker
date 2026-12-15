// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf16"
)

const (
	deviceIP = "192.168.78.1"
	hostIP   = "192.168.78.2"
	mtu      = 1500
)

type mac [6]byte

var (
	host      = [4]byte{192, 168, 78, 2}
	device    = [4]byte{192, 168, 78, 1}
	broadcast = mac{255, 255, 255, 255, 255, 255}
)

// The SL1 also uses 1D6B:0104, with a serial port on MI_00 and NCM on MI_02.
func matchesECM(instance, product string, compatible []string) bool {
	if product != "CMCC-S1" && product != "MINI-S1" {
		return false
	}
	if !strings.HasPrefix(strings.ToUpper(instance), `USB\VID_1D6B&PID_0104&MI_00\`) {
		return false
	}
	return slices.ContainsFunc(compatible, func(id string) bool {
		return strings.EqualFold(id, `USB\Class_02&SubClass_06&Prot_00`) ||
			strings.EqualFold(id, `USB\Class_02&SubClass_06`)
	})
}

// Parse the active ECM function only. A following CDC ACM function belongs to usbser.
type ecmConfig struct {
	macIndex byte
	in, out  byte
}

func parseConfig(data []byte) (ecmConfig, error) {
	var cfg ecmConfig
	if len(data) < 9 || data[0] != 9 || data[1] != 2 || int(binary.LittleEndian.Uint16(data[2:])) != len(data) {
		return cfg, errors.New("invalid USB configuration length")
	}
	var control, activeData, paired bool
	for len(data) != 0 {
		if len(data) < 2 || data[0] < 2 || int(data[0]) > len(data) {
			return cfg, errors.New("truncated USB descriptor")
		}
		d := data[:data[0]]
		data = data[len(d):]
		switch d[1] {
		case 4: // interface
			control = len(d) >= 9 && d[2] == 0 && d[3] == 0 && d[5] == 2 && d[6] == 6 && d[7] == 0
			activeData = len(d) >= 9 && d[2] == 1 && d[3] == 1 && d[5] == 10 && d[7] == 0
		case 0x24: // CDC union and Ethernet networking descriptors
			if control && len(d) >= 5 && d[2] == 6 && d[3] == 0 && d[4] == 1 {
				paired = true
			}
			if control && len(d) >= 13 && d[2] == 15 && binary.LittleEndian.Uint16(d[8:]) >= mtu+14 {
				cfg.macIndex = d[3]
			}
		case 5: // bulk endpoint
			if activeData && len(d) >= 7 && d[3]&3 == 2 && d[2]&15 != 0 {
				if d[2]&0x80 != 0 {
					cfg.in = d[2]
				} else {
					cfg.out = d[2]
				}
			}
		}
	}
	if !paired || cfg.macIndex == 0 || cfg.in == 0 || cfg.out == 0 {
		return cfg, errors.New("expected ECM control 0, data 1 alt 1 and two bulk endpoints")
	}
	return cfg, nil
}

func descriptorString(d []byte) (string, error) {
	if len(d) < 2 || len(d)%2 != 0 || int(d[0]) != len(d) || d[1] != 3 {
		return "", errors.New("invalid USB string descriptor")
	}
	units := make([]uint16, (len(d)-2)/2)
	for i := range units {
		units[i] = binary.LittleEndian.Uint16(d[2+i*2:])
	}
	return string(utf16.Decode(units)), nil
}

func parseMAC(d []byte) (mac, error) {
	var address mac
	s, err := descriptorString(d)
	if err != nil || len(s) != 12 {
		return address, errors.New("invalid CDC Ethernet MAC descriptor")
	}
	if _, err = hex.Decode(address[:], []byte(s)); err != nil || !address.valid() {
		return mac{}, fmt.Errorf("invalid CDC Ethernet MAC %q", s)
	}
	return address, nil
}

func (address mac) valid() bool { return address != mac{} && address[0]&1 == 0 }

// Windows sees an IPv4-only point-to-point adapter. Learn the real device MAC
// over ARP because the speaker can override its USB host MAC independently.
func arpFrame(local, peer mac) []byte {
	frame := make([]byte, 60)
	copy(frame[6:], local[:])
	copy(frame[12:], []byte{8, 6, 0, 1, 8, 0, 6, 4, 0, 1})
	copy(frame[22:], local[:])
	copy(frame[28:], host[:])
	copy(frame[38:], device[:])
	if peer == (mac{}) {
		copy(frame, broadcast[:])
	} else {
		frame[21] = 2
		copy(frame, peer[:])
		copy(frame[32:], peer[:])
	}
	return frame
}

func arpSender(frame []byte, local mac) (mac, bool) {
	if len(frame) < 42 || !slices.Equal(frame[12:21], []byte{8, 6, 0, 1, 8, 0, 6, 4, 0}) ||
		[4]byte(frame[28:]) != device || [4]byte(frame[38:]) != host {
		return mac{}, false
	}
	peer := mac(frame[22:])
	if !peer.valid() || peer == local || peer != mac(frame[6:]) {
		return mac{}, false
	}
	switch frame[21] {
	case 1:
		if mac(frame) == broadcast || mac(frame) == local {
			return peer, true
		}
	case 2:
		if mac(frame) == local && mac(frame[32:]) == local {
			return peer, false
		}
	}
	return mac{}, false
}

func ipv4(packet []byte, src, dst [4]byte) []byte {
	if len(packet) < 20 || packet[0]>>4 != 4 || [4]byte(packet[12:]) != src || [4]byte(packet[16:]) != dst {
		return nil
	}
	size := int(binary.BigEndian.Uint16(packet[2:]))
	header := int(packet[0]&15) * 4
	if header < 20 || size < header || size > len(packet) || size > mtu {
		return nil
	}
	return packet[:size]
}

func encapsulate(packet []byte, local, peer mac) []byte {
	packet = ipv4(packet, host, device)
	if packet == nil || !peer.valid() {
		return nil
	}
	frame := make([]byte, max(60, 14+len(packet)))
	copy(frame, peer[:])
	copy(frame[6:], local[:])
	frame[12] = 8
	copy(frame[14:], packet)
	return frame
}

func decapsulate(frame []byte, local, peer mac) []byte {
	if len(frame) < 14 || mac(frame) != local || mac(frame[6:]) != peer || frame[12] != 8 || frame[13] != 0 {
		return nil
	}
	return ipv4(frame[14:], device, host)
}

// decapsulate has already checked the IP addresses and trimmed Ethernet padding.
// Confirm only data from port 80, ignoring handshakes, resets and bare ACKs.
func isWebReply(packet []byte) bool {
	if len(packet) < 40 || packet[9] != 6 || binary.BigEndian.Uint16(packet[6:])&0x1fff != 0 {
		return false
	}
	ipHeader := int(packet[0]&15) * 4
	if ipHeader < 20 || ipHeader+20 > len(packet) {
		return false
	}
	tcp := packet[ipHeader:]
	const syn, rst, ack = 0x02, 0x04, 0x10
	if binary.BigEndian.Uint16(tcp) != 80 || tcp[13]&(syn|rst|ack) != ack {
		return false
	}
	tcpHeader := int(tcp[12]>>4) * 4
	return tcpHeader >= 20 && tcpHeader < len(tcp)
}
