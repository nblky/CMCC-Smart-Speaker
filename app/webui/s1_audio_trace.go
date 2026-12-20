// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
)

// Only fixed labels go into reports. Legacy tr-volume requests carry no
// protocol identity. Speaker OS validates the separate L1 frames at reception.
type volumeOrigin struct {
	name string
	held time.Duration
}

func socketVolumeOrigin(peer string) volumeOrigin {
	if strings.HasPrefix(peer, "/run/cmcc-sserverd/reply-") {
		return volumeOrigin{name: "sserverd"}
	}
	if strings.HasPrefix(peer, "/run/cmcc-volume-") && strings.HasSuffix(peer, "/reply") {
		return volumeOrigin{name: "tr-volume"}
	}
	return volumeOrigin{name: "socket"}
}

type s1AudioEvent struct {
	atMS          int64
	name          string
	heldMS        uint32
	before, after uint8
	failed        bool
}

// Bounded RAM history for a live diagnostic download. Do not copy raw
// service logs, peer names, speech or transcripts into this buffer.
type s1AudioTrace struct {
	sync.Mutex
	events [32]s1AudioEvent
	next   int
}

var s1AudioHistory s1AudioTrace

func (h *s1AudioTrace) record(origin volumeOrigin, before, after int) {
	if model != "CMCC-S1" {
		return
	}
	h.Lock()
	h.events[h.next] = s1AudioEvent{atMS: time.Now().UnixMilli(), name: origin.name,
		heldMS: uint32(origin.held.Milliseconds()), before: uint8(before), after: uint8(after)}
	h.next = (h.next + 1) % len(h.events)
	h.Unlock()
}

func (h *s1AudioTrace) report(b *strings.Builder) {
	h.Lock()
	events, next := h.events, h.next
	h.Unlock()
	for i := range events {
		e := events[(next+i)%len(events)]
		if e.name == "" {
			continue
		}
		fmt.Fprintf(b, "%s %s", time.UnixMilli(e.atMS).UTC().Format("2006-01-02T15:04:05.000Z"), e.name)
		if e.heldMS != 0 {
			fmt.Fprintf(b, " held_ms=%d", e.heldMS)
		}
		if !strings.HasPrefix(e.name, "voice=") && !strings.HasPrefix(e.name, "transport=") {
			fmt.Fprintf(b, " level=%d->%d", e.before, e.after)
		}
		if e.failed {
			b.WriteString(" result=failed")
		}
		b.WriteByte('\n')
	}
}

func s1RecordVoice(phase string) {
	if !rustMixer {
		s1AudioHistory.record(volumeOrigin{name: "voice=" + phase}, 0, 0)
		return
	}
	for i, name := range s1Phases {
		if phase == name {
			_ = s1MixerAck('F', byte(i))
			return
		}
	}
}

func s1ReportAudio(b *strings.Builder) {
	if !rustMixer {
		s1AudioHistory.report(b)
		return
	}
	defer s1PlaybackHistory.report(b)
	var data [2 + 32*16 + 1]byte
	n, err := s1MixerRequest([]byte{'H', 1}, data[:], 500*time.Millisecond)
	var snapshot s1AudioTrace
	if err != nil || snapshot.decodeRust(data[:n]) != nil {
		b.WriteString("unavailable\n")
		return
	}
	snapshot.report(b)
}

func (h *s1AudioTrace) decodeRust(data []byte) error {
	invalid := errors.New("invalid Rust audio trace")
	if len(data) < 2 || data[0] != '+' || int(data[1]) > len(h.events) || len(data) != 2+16*int(data[1]) {
		return invalid
	}
	for i := 0; i < int(data[1]); i++ {
		row := data[2+i*16:]
		source := int(row[12])
		e := s1AudioEvent{atMS: int64(binary.LittleEndian.Uint64(row)), heldMS: binary.LittleEndian.Uint32(row[8:]), before: row[13], after: row[14], failed: row[15] == 1}
		if e.atMS < 0 || e.atMS > 253402300799999 || row[15] > 1 || e.before > 100 || e.after > 100 || (e.failed && e.before != e.after) {
			return invalid
		}
		switch {
		case source == 114 || source == 115:
			if e.heldMS < 55 {
				return invalid
			}
			if source == 114 {
				e.name = "key-114"
			} else {
				e.name = "key-115"
			}
		case source > 0 && source < len(s1Sources) && e.heldMS == 0:
			e.name = s1Sources[source]
		case source >= 128 && source < 128+len(s1Phases) && e.before == 0 && e.after == 0 && e.heldMS == 0 && !e.failed:
			e.name = "voice=" + s1Phases[source-128]
		default:
			return invalid
		}
		h.events[i] = e
	}
	return nil
}
