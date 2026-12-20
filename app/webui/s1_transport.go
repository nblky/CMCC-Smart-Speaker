// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"encoding/binary"
	"log"
	"strconv"
	"sync/atomic"
)

// The board owns receiver selection. IDs 1..4 are playing, 5..8 paused.
// Preserve focus across pause even when another receiver has stale metadata.
var s1SourcesByID = [...]string{"", "airplay", "dlna", "bluetooth", "queue"}
var s1Target atomic.Uint32
var s1RemoteBusy atomic.Bool

func s1Focus(previous int, states [5]string) int {
	for _, phase := range []string{"playing", "paused"} {
		offset := 0
		if phase == "paused" {
			offset = 4
		}
		if previous > 4 {
			previous -= 4
		}
		if previous > 0 && previous <= 4 && states[previous] == phase {
			return previous + offset
		}
		for i := 1; i < len(states); i++ {
			if states[i] == phase {
				return i + offset
			}
		}
	}
	return 0
}

func s1PublishTransport(target int) {
	cmccNotify("CMCC_TRANSPORT:" + strconv.Itoa(target))
}

func s1TransportPacket(frame []byte, now, last uint64) (byte, int, uint64) {
	if len(frame) != 12 || frame[0] != 'T' || frame[1] != '1' {
		return 0, 0, last
	}
	target, action := int(frame[2]), frame[3]
	stamp := binary.LittleEndian.Uint64(frame[4:])
	if stamp == 0 || stamp > now || now-stamp > 750 || stamp <= last {
		return 0, 0, last
	}
	if target == 0 && (action == 'U' || action == 'D') {
		if last != 0 && stamp-last < 350 {
			return 0, 0, last
		}
	} else if target < 1 || target > 8 || !(action == 'S' || action == 'P' && target <= 4 || action == 'R' && target > 4) {
		return 0, 0, last
	}
	return action, target, stamp
}

func s1HACommand(action byte, target int, at uint64) {
	if target == 0 {
		state, revision := cmccSnapshot()
		if state.MediaMuted {
			return
		}
		delta := -1
		if action == 'U' {
			delta = 1
		}
		if err := changeCMCCAudio("volume-percent", cmccKeyVolume(state.Percent, delta), &revision, volumeOrigin{name: "esphome"}); err != nil {
			log.Printf("S1 ESPHome volume step: %v", err)
		}
		return
	}
	if !s1RemoteBusy.CompareAndSwap(false, true) {
		return
	}
	go func() {
		defer s1RemoteBusy.Store(false)
		if now := s1MonotonicMillis(); now < at || now-at > 750 || int(s1Target.Load()) != target {
			return
		}
		name := s1SourcesByID[(target-1)%4+1]
		var err error
		if name == "queue" {
			err = controlMusic(map[byte]string{'P': "pause", 'R': "resume", 'S': "stop"}[action], 0)
		} else {
			err = remotePlayback(name, map[byte]string{'P': "Pause", 'R': "Play", 'S': "Stop"}[action])
		}
		s1TracePlayback("esphome", name, action, err)
	}()
}

func s1TracePlayback(origin, source string, action byte, err error) {
	if !rustMixer {
		return
	}
	result := "sent"
	if err != nil {
		result = "failed"
	}
	s1PlaybackHistory.record(volumeOrigin{name: "transport=" + origin + " source=" + source + " command=" + string(action) + " result=" + result}, 0, 0)
}

var s1PlaybackHistory s1AudioTrace

// Re-evaluate the live receiver states at command time. A previously playing
// cast has priority over other paused sources when resuming.
func s1PlaybackTarget(local musicStatus, states map[string]receiver) int {
	if local.State == "loading" || local.State == "playing" {
		return 4
	}
	prev := int(s1Target.Load())
	if prev == 0 && local.State == "paused" {
		prev = 4
	}
	return s1Focus(prev, [5]string{"", states["airplay"].State, states["dlna"].State, states["bluetooth"].State, local.State})
}
