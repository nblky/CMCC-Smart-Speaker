// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"bufio"
	"context"
	"fmt"
	"log"
	"math"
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
	levels              [4]float64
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

func miniVoiceStatus() map[string]any {
	frame := speakerRingFrame()
	miniWake.Lock()
	defer miniWake.Unlock()
	phase := miniWakePhaseLocked()
	ready := phase == "idle" || phase == "listening"
	var levels []float64
	if ready {
		levels = append(levels, miniWake.levels[:]...)
	}
	return map[string]any{"phase": phase, "wakeWord": "小度小度", "wakeAvailable": exists(miniWakeRoot + "/listen"),
		"arrayReady": ready, "microphoneDbfs": levels, "direction": nil, "echoCancellation": false, "orientationReady": false, "ringLights": frame}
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
			log.Printf("MINI-S1 wake: %v", err)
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
	capture := exec.CommandContext(ctx, "arecord", "-q", "-D", "hw:0,1", "-r", "16000", "-c", "4", "-f", "S16_LE", "-t", "raw")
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
		event := scanner.Text()
		now := time.Now()
		miniWake.Lock()
		if !miniWake.muted {
			if event == "wake" {
				miniWake.lastWake = now
			} else {
				var p [4]uint32
				if n, _ := fmt.Sscanf(event, "power %d %d %d %d", &p[0], &p[1], &p[2], &p[3]); n == 4 {
					miniWake.lastFrame = now
					for i, v := range p {
						miniWake.levels[i] = 10 * math.Log10(math.Max(1, float64(v))/(32768*32768))
					}
				}
			}
		}
		miniWake.Unlock()
	}
	cancel()
	if err = worker.Wait(); err != nil {
		return err
	}
	return scanner.Err()
}
