// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os/exec"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"
)

type musicStatus struct {
	musicItem
	Source  string `json:"source"`
	State   string `json:"state"`
	Elapsed int    `json:"elapsed"`
	Error   string `json:"error,omitempty"`
	Count   int    `json:"count"`
}

var musicPlayer struct {
	sync.Mutex
	status     musicStatus
	queue      []musicItem
	index      int
	cancel     context.CancelFunc
	generation uint64
	started    time.Time
}

func currentMusic() musicStatus {
	musicPlayer.Lock()
	defer musicPlayer.Unlock()
	return musicPlayer.status
}

// Ignore receiver status requests that were already in flight at handoff.
func followMusicFocus(sampled time.Time, remote bool) bool {
	musicPlayer.Lock()
	defer musicPlayer.Unlock()
	if musicPlayer.status.State != "playing" {
		return false
	}
	if remote && sampled.After(musicPlayer.started) {
		cancelMusicLocked()
		musicPlayer.status.State = "paused"
		return false
	}
	return true
}

func pauseMusicReceivers(ctx context.Context) error {
	if !s1ReceiverPlaying.Load() {
		return nil
	}
	for name, receiver := range mediaStatus() {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if receiver.State == "playing" {
			if err := remotePlayback(name, "Pause"); err != nil {
				return errors.New("请先暂停当前投播")
			}
		}
	}
	return nil
}

func playMusic(source string, items []musicItem, index int) error {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		return errors.New("缺少音频解码器")
	}
	if _, err := exec.LookPath("aplay"); err != nil {
		return errors.New("缺少音频输出程序")
	}
	musicPlayer.Lock()
	defer musicPlayer.Unlock()
	musicPlayer.queue = items
	musicPlayer.status.Source = source
	startMusicLocked(index, 0)
	return nil
}

func cancelMusicLocked() {
	musicPlayer.generation++
	if musicPlayer.cancel != nil {
		musicPlayer.cancel()
		musicPlayer.cancel = nil
	}
}

func stopMusicSource(source string) {
	musicPlayer.Lock()
	defer musicPlayer.Unlock()
	if musicPlayer.status.Source == source {
		clearMusicLocked()
	}
}

func clearMusicLocked() {
	cancelMusicLocked()
	musicPlayer.status = musicStatus{}
	musicPlayer.queue = nil
}

func controlMusic(action string, offset int) error {
	musicPlayer.Lock()
	defer musicPlayer.Unlock()
	p := &musicPlayer.status
	n := len(musicPlayer.queue)
	if n == 0 {
		return errors.New("请先选择曲目")
	}
	switch action {
	case "stop":
		clearMusicLocked()
	case "pause":
		cancelMusicLocked()
		p.State = "paused"
	case "resume":
		if p.State != "paused" && p.State != "error" {
			return nil
		}
		startMusicLocked(musicPlayer.index, p.Elapsed)
	case "next":
		startMusicLocked((musicPlayer.index+1)%n, 0)
	case "prev":
		startMusicLocked((musicPlayer.index+n-1)%n, 0)
	case "seek":
		if p.Source == "radio" || offset < 0 || offset > p.Duration {
			return errors.New("当前位置不可用")
		}
		if p.State == "paused" {
			p.Elapsed = offset
		} else {
			startMusicLocked(musicPlayer.index, offset)
		}
	default:
		return errors.New("无效播放操作")
	}
	return nil
}

func startMusicLocked(index, offset int) {
	cancelMusicLocked()
	source := musicPlayer.status.Source
	if source == "radio" {
		offset = 0
	}
	item := musicPlayer.queue[index]
	musicPlayer.index = index
	musicPlayer.status = musicStatus{musicItem: item, Source: source, State: "loading", Elapsed: offset, Count: len(musicPlayer.queue)}
	gen := musicPlayer.generation
	ctx, cancel := context.WithCancel(context.Background())
	musicPlayer.cancel = cancel
	share := savedShare()
	go func() {
		defer cancel()
		err := runMusic(ctx, source, item, share, offset, gen)
		musicPlayer.Lock()
		defer musicPlayer.Unlock()
		if musicPlayer.generation != gen {
			return
		}
		if err != nil || source == "radio" {
			musicPlayer.status.State = "error"
			musicPlayer.status.Error = "播放中断，请检查网络或音频格式"
			if err != nil {
				musicPlayer.status.Error = err.Error()
			}
		} else if index+1 < len(musicPlayer.queue) {
			startMusicLocked(index+1, 0)
		} else {
			clearMusicLocked()
		}
	}()
}

// Let FFmpeg seek without exposing share credentials or signed URLs to the
// browser, process arguments, or other clients on the LAN.
func musicStream(ctx context.Context, source string, item musicItem, s musicShare) (http.HandlerFunc, error) {
	switch source {
	case "nas":
		if !validMusicPath(item.ID) || !musicAudioFile(item.ID) {
			return nil, errors.New("无效的曲目")
		}
		return func(w http.ResponseWriter, r *http.Request) {
			share, err := s.connect(r.Context())
			if err != nil {
				w.WriteHeader(503)
				return
			}
			defer share.close()
			file, err := share.open(path.Join(s.Root, item.ID))
			if err != nil {
				w.WriteHeader(404)
				return
			}
			w.Header().Set("Content-Type", "application/octet-stream")
			http.ServeContent(w, r, item.Title, time.Time{}, shareFile{file, item.Size})
		}, nil
	case "radio":
		return func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "audio/aac")
			_ = streamRadio(r.Context(), w, item.ID)
		}, nil
	}
	link, err := resolveMusic(ctx, source, item.ID)
	if err != nil {
		return nil, err
	}
	return func(w http.ResponseWriter, r *http.Request) {
		req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, link, nil)
		if err != nil {
			w.WriteHeader(502)
			return
		}
		if value := r.Header.Get("Range"); value != "" {
			req.Header.Set("Range", value)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			w.WriteHeader(502)
			return
		}
		defer resp.Body.Close()
		for _, k := range []string{"Content-Type", "Content-Length", "Accept-Ranges", "Content-Range"} {
			if value := resp.Header.Get(k); value != "" {
				w.Header().Set(k, value)
			}
		}
		w.WriteHeader(resp.StatusCode)
		_, _ = io.Copy(w, resp.Body)
	}, nil
}

func runMusic(ctx context.Context, source string, item musicItem, share musicShare, offset int, gen uint64) error {
	stream, err := musicStream(ctx, source, item, share)
	if err != nil {
		return err
	}
	if err := pauseMusicReceivers(ctx); err != nil {
		return err
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	route := "/" + randomID()
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+route, stream)
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 4 * time.Second, BaseContext: func(net.Listener) context.Context { return ctx }}
	defer srv.Close()
	go srv.Serve(listener)
	rate := "48000"
	if model == "CMCC-SL1" {
		rate = "44100"
	}
	args := []string{"-nostdin", "-nostats", "-loglevel", "info", "-progress", "pipe:2", "-rw_timeout", "15000000", "-protocol_whitelist", "http,tcp"}
	if source == "radio" {
		args = append(args, "-f", "aac", "-analyzeduration", "300000", "-probesize", "8192")
	}
	if offset > 0 {
		args = append(args, "-ss", strconv.Itoa(offset))
	}
	args = append(args, "-i", "http://"+listener.Addr().String()+route, "-map", "0:a:0", "-ac", "2", "-ar", rate, "-f", "s16le", "pipe:1")
	decode := exec.CommandContext(ctx, "ffmpeg", args...)
	pcm, err := decode.StdoutPipe()
	if err != nil {
		return err
	}
	progress, err := decode.StderrPipe()
	if err != nil {
		return err
	}
	out := exec.CommandContext(ctx, "aplay", "-q", "-D", boardValue("CMCC_RECEIVER_PCM", "cmcc_speaker"), "-t", "raw", "-f", "S16_LE", "-c", "2", "-r", rate)
	out.Stdin = pcm
	if err = decode.Start(); err != nil {
		return errors.New("无法启动解码器")
	}
	if err = out.Start(); err != nil {
		decode.Process.Kill()
		decode.Wait()
		return errors.New("无法打开扬声器")
	}
	// The child owns the only read end. If ALSA exits, FFmpeg gets EPIPE.
	pcm.Close()
	scan := bufio.NewScanner(progress)
	for scan.Scan() {
		line := scan.Text()
		if duration, ok := strings.CutPrefix(strings.TrimSpace(line), "Duration: "); ok && source == "nas" {
			var h, m int
			var seconds float64
			if _, err := fmt.Sscanf(duration, "%d:%d:%f", &h, &m, &seconds); err == nil {
				musicPlayer.Lock()
				if musicPlayer.generation == gen {
					musicPlayer.status.Duration = h*3600 + m*60 + int(seconds)
				}
				musicPlayer.Unlock()
			}
			continue
		}
		raw, ok := strings.CutPrefix(line, "out_time_us=")
		if !ok {
			continue
		}
		us, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || us <= 0 {
			continue
		}
		musicPlayer.Lock()
		if musicPlayer.generation == gen {
			if musicPlayer.status.State == "loading" {
				musicPlayer.started = time.Now()
			}
			musicPlayer.status.State = "playing"
			musicPlayer.status.Elapsed = offset + int(us/1000000)
		}
		musicPlayer.Unlock()
	}
	if scan.Err() != nil {
		decode.Process.Kill()
	}
	decodeErr := decode.Wait()
	if err = out.Wait(); err != nil || decodeErr != nil {
		return errors.New("音频读取或解码失败")
	}
	return nil
}
