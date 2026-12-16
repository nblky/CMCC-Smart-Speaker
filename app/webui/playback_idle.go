// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"context"
	"log"
	"os/exec"
	"time"
)

// The optional silent stream holds the board's shared mixer open between
// tracks. Bypass the media path so it doesn't acquire cast focus or change gain.
var stopPlaybackIdle context.CancelFunc

func setPlaybackKeepAlive(on bool) {
	if stopPlaybackIdle != nil {
		stopPlaybackIdle()
		stopPlaybackIdle = nil
	}
	if !on {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	stopPlaybackIdle = cancel
	rate := boardValue("CMCC_PLAYBACK_RATE", "48000")
	go func() {
		for ctx.Err() == nil {
			cmd := exec.CommandContext(ctx, "aplay", "-q", "-D", "cmcc_mix", "-t", "raw", "-f", "S16_LE", "-c", "2", "-r", rate, "/dev/zero")
			if err := cmd.Run(); err != nil && ctx.Err() == nil {
				log.Printf("idle playback: %v", err)
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(10 * time.Second):
			}
		}
	}()
}
