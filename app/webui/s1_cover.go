// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"time"

	"cmcc-speaker/webui/internal/acoustics"
)

// Protected by measurementMu. Never hold a lock or retain audio while
// waiting for the user to cover the next hole.
type s1CoverSession struct {
	id      string
	expires time.Time
	next    int
	order   [4]int
}

var s1Cover s1CoverSession

func (s *s1CoverSession) accept(step int, data []int16) error {
	if step == 0 || step == 5 {
		if !acoustics.S1Uncovered(data) {
			return errors.New("check all four open microphones")
		}
		return nil
	}
	ch, ok := acoustics.CoveredMicrophone(data, 10, 4)
	if !ok {
		return errors.New("covered microphone unclear")
	}
	for _, prev := range s.order[:step-1] {
		if prev == ch {
			return errors.New("microphone already mapped to another position")
		}
	}
	s.order[step-1] = ch
	return nil
}

func s1CoverStep(ctx context.Context, id string, step int) (string, error) {
	if step == -1 && id == s1Cover.id {
		s1Cover = s1CoverSession{}
		return "", nil
	}
	if step == 0 {
		var token [12]byte
		if _, err := rand.Read(token[:]); err != nil {
			return "", err
		}
		s1Cover = s1CoverSession{id: hex.EncodeToString(token[:])}
	} else if step < 1 || step > 5 || id != s1Cover.id || step != s1Cover.next || time.Now().After(s1Cover.expires) {
		return "", errors.New("restart microphone setup")
	}
	if cmccReceiverPlaying.Load() || time.Now().UnixNano() < cmccHAMediaUntil.Load() {
		return "", errors.New("pause music before measuring room acoustics")
	}
	data, err := cmccCaptureAcoustics(2, nil)
	if err != nil {
		return "", err
	}
	if cmccReceiverPlaying.Load() || time.Now().UnixNano() < cmccHAMediaUntil.Load() || cmccVoicePhase() != "idle" || exists("/run/cmcc-mic-muted") {
		return "", errors.New("voice service must be idle with microphones enabled")
	}
	if err := s1Cover.accept(step, data); err != nil {
		return "", err
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if step < 5 {
		s1Cover.next = step + 1
		s1Cover.expires = time.Now().Add(90 * time.Second)
		return s1Cover.id, nil
	}
	if !validCMCCOrientation(s1Cover.order) {
		return "", errors.New("restart microphone setup")
	}
	cmccArray.Lock()
	defer cmccArray.Unlock()
	profile := cmccArray.profile
	profile.Orientation = s1Cover.order
	return "", saveCMCCAcoustics(profile)
}
