// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"strconv"
	"sync"
	"time"
)

// K1 is a one-way notification. It never waits for a reply from Go while
// the same Rust thread is responsible for replying to mixer requests.
type s1Key struct {
	code uint16
	held time.Duration
	at   uint64
}

func isKeyOwner(pid int) bool {
	if pid <= 1 || read("/run/cmcc-sserverd/pid") != strconv.Itoa(pid) {
		return false
	}
	path := "/usr/bin/cmcc-sserverd"
	if exists("/etc/cmcc-s1-service.pub") && exists("/run/cmcc-service/active/cmcc-sserverd") {
		path = "/run/cmcc-service/active/cmcc-sserverd"
	}
	expected, err := os.Stat(path)
	actual, procErr := os.Stat("/proc/" + strconv.Itoa(pid) + "/exe")
	return err == nil && procErr == nil && os.SameFile(expected, actual)
}

func (k s1Key) fresh(now uint64) bool { return k.at > 0 && k.at <= now && now-k.at <= 750 }

func decodeKeyFrame(data []byte, now uint64) (s1Key, bool) {
	if len(data) != 16 || data[0] != 'K' || data[1] != '1' || data[2] > 1 {
		return s1Key{}, false
	}
	key := s1Key{code: uint16(data[3]), held: time.Duration(binary.LittleEndian.Uint32(data[4:8])) * time.Millisecond, at: binary.LittleEndian.Uint64(data[8:])}
	switch key.code {
	case cmccKeyVolumeDown, cmccKeyVolumeUp, cmccKeyPlayPause, cmccKeyPhone, cmccKeyMicMute:
	default:
		return s1Key{}, false
	}
	if !key.fresh(now) || (data[2] == 0 && key.held != 0) || (data[2] == 1 && key.held < cmccKeyMinHold) {
		return s1Key{}, false
	}
	return key, true
}

func handleS1Keys(keys <-chan s1Key) {
	for key := range keys {
		if key.fresh(s1MonotonicMillis()) {
			action := speakerKeyGesture(key.code, key.held)
			if key.code != cmccKeyVolumeDown && key.code != cmccKeyVolumeUp {
				s1PlaybackHistory.record(key.trace(action), 0, 0)
			}
			if action != 0 {
				handleSpeakerKey(action, key.held)
			}
		}
	}
}

func (k s1Key) trace(action uint16) volumeOrigin {
	name := "ignored"
	switch action {
	case cmccKeyMicMute:
		name = "mic"
	case cmccKeyPlayPause:
		name = "play-pause"
	case cmccKeyPlayPause | cmccKeyHoldFlag:
		name = "bluetooth"
	case cmccKeyPhone:
		name = "wake"
	case speakerKeyProvision:
		name = "provision"
	}
	return volumeOrigin{name: fmt.Sprintf("transport=key code=%d gesture=%s", k.code, name), held: k.held}
}

// Sample the existing IIO channel only for the duration of a diagnostic
// request. This path never injects a key, takes evdev ownership or saves data.
var s1KeyProbeMu sync.Mutex

type s1ADCSample struct {
	ElapsedMS int64 `json:"elapsedMs"`
	Raw       int   `json:"raw"`
}

func sampleS1Keys(ctx context.Context) (any, error) {
	if !s1KeyProbeMu.TryLock() {
		return nil, errors.New("key probe busy")
	}
	defer s1KeyProbeMu.Unlock()
	const prefix = "/sys/bus/iio/devices/iio:device0/in_voltage"
	scale, _ := strconv.ParseFloat(read(prefix+"_scale"), 64)
	start := time.Now()
	tick := time.NewTicker(40 * time.Millisecond)
	defer tick.Stop()
	var samples [100]s1ADCSample
	for i := range samples {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-tick.C:
		}
		raw, err := strconv.ParseUint(read(prefix+"0_raw"), 10, 16)
		if err != nil {
			return nil, errors.New("key ADC unavailable")
		}
		samples[i] = s1ADCSample{time.Since(start).Milliseconds(), int(raw)}
	}
	return map[string]any{"scaleMv": scale, "samples": samples[:]}, nil
}
