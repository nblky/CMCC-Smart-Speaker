// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"bufio"
	"context"
	"log"
	"os"
	"os/exec"
	"sync"
	"time"
)

const miniWakeRoot = "/opt/mini-s1-wake"

var miniWake struct {
	sync.Mutex
	muted               bool
	stop                context.CancelFunc
	done                chan struct{}
	lastFrame, lastWake time.Time
	promptPlaying       bool
	promptTail          time.Time
}

func muteMiniWake(muted bool) {
	miniWake.Lock()
	miniWake.muted = muted
	stop, done := miniWake.stop, miniWake.done
	if muted {
		miniWake.lastWake = time.Time{}
	}
	miniWake.Unlock()
	if muted && stop != nil {
		stop()
		<-done
	}
}

func setMiniWakePromptPlaying(playing bool) {
	miniWake.Lock()
	defer miniWake.Unlock()
	miniWake.promptPlaying = playing
	if !playing {
		// A wake event can still arrive for samples queued before aplay drained.
		miniWake.promptTail = time.Now().Add(350 * time.Millisecond)
	}
}

func miniWakePhaseLocked() string {
	if miniWake.muted {
		return "muted"
	}
	if time.Since(miniWake.lastFrame) > 2*time.Second {
		return "offline"
	}
	if time.Since(miniWake.lastWake) < 2*time.Second {
		return "listening"
	}
	return "idle"
}

func miniWakePhase() string {
	miniWake.Lock()
	defer miniWake.Unlock()
	return miniWakePhaseLocked()
}

func triggerMiniWake(manual bool) {
	now := time.Now()
	miniWake.Lock()
	ready := !miniWake.muted && now.Sub(miniWake.lastFrame) <= 2*time.Second
	accepted := ready && (manual || (!miniWake.promptPlaying && !now.Before(miniWake.promptTail) &&
		now.Sub(miniWake.lastWake) >= 2*time.Second))
	if accepted {
		miniWake.lastWake = now
	}
	miniWake.Unlock()
	if accepted {
		playCMCCPrompt(cmccWakePrompt)
	}
}

func followMiniWake() {
	if !exists(miniWakeRoot + "/listen") {
		return
	}
	for {
		miniWake.Lock()
		if miniWake.muted {
			miniWake.Unlock()
			time.Sleep(200 * time.Millisecond)
			continue
		}
		ctx, stop := context.WithCancel(context.Background())
		done := make(chan struct{})
		miniWake.stop, miniWake.done = stop, done
		miniWake.Unlock()
		err := runMiniWake(ctx)
		if err != nil && ctx.Err() == nil {
			log.Printf("MINI S1I wake: %v", err)
		}
		stop()
		miniWake.Lock()
		miniWake.stop, miniWake.done = nil, nil
		miniWake.lastFrame = time.Time{}
		close(done)
		miniWake.Unlock()
		time.Sleep(time.Second)
	}
}

func runMiniWake(ctx context.Context) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	capture := exec.CommandContext(ctx, "mini-s1-array")
	capture.Stderr = os.Stderr
	audio, err := capture.StdoutPipe()
	if err != nil {
		return err
	}
	defer audio.Close()
	worker := exec.CommandContext(ctx, "chroot", miniWakeRoot, "/lib/ld.so.1", "--library-path", "/lib:/usr/lib", "/listen")
	// Pump PCM through this process so both children see a closed pipe on shutdown.
	worker.Stdin = bufio.NewReader(audio)
	worker.Stderr = os.Stderr
	events, err := worker.StdoutPipe()
	if err != nil {
		return err
	}
	defer events.Close()
	if err = capture.Start(); err != nil {
		return err
	}
	defer func() { cancel(); capture.Wait() }()
	if err = worker.Start(); err != nil {
		return err
	}
	scanner := bufio.NewScanner(events)
	for scanner.Scan() {
		switch scanner.Text() {
		case "frame":
			miniWake.Lock()
			if !miniWake.muted {
				miniWake.lastFrame = time.Now()
			}
			miniWake.Unlock()
		case "wake":
			triggerMiniWake(false)
		}
	}
	cancel()
	if err = worker.Wait(); err != nil {
		return err
	}
	return scanner.Err()
}
