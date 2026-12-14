// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Station IDs and names from the Xiaozhi SDK's configs/fm.json (2026-11-25).
//
//go:embed radio.tsv
var stationList string

type musicItem struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Artist   string `json:"artist,omitempty"`
	Folder   bool   `json:"folder,omitempty"`
	Size     int64  `json:"bytes,omitempty"`
	Duration int    `json:"duration,omitempty"`
}

func radioStations() []musicItem {
	rows := strings.Split(strings.TrimSpace(stationList), "\n")
	stations := make([]musicItem, 0, len(rows))
	for _, row := range rows {
		id, name, ok := strings.Cut(row, "\t")
		if ok {
			stations = append(stations, musicItem{ID: id, Title: name})
		}
	}
	return stations
}

type musicRequest struct {
	Source, ID, Dir, Query, Action string
	Method                         string
	Share                          musicShare
	Offset                         int
}

var shareUpdate sync.Mutex

func serveMusic(w http.ResponseWriter, r *http.Request, action string) {
	var in musicRequest
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&in) != nil {
		fail(w, 400, "无效的音乐请求")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
	defer cancel()
	result, err := musicAction(ctx, action, in)
	if err != nil {
		fail(w, 400, err.Error())
		return
	}
	reply(w, 200, result)
}

func musicAction(ctx context.Context, action string, in musicRequest) (any, error) {
	switch action {
	case "settings":
		s := savedShare()
		s.Password = ""
		return map[string]any{"share": s, "netease": musicSignedIn("netease"), "qq": musicSignedIn("qq")}, nil
	case "mount", "unmount":
		if !shareUpdate.TryLock() {
			return nil, errors.New("正在连接共享")
		}
		defer shareUpdate.Unlock()
		if action == "unmount" {
			if err := saveSetting("music-share.json", []byte("{}")); err != nil {
				return nil, err
			}
			stopMusicSource("nas")
			return true, nil
		}
		s := in.Share
		s.URL = strings.TrimSuffix(strings.TrimSpace(s.URL), "/")
		s.Root = strings.Trim(strings.TrimSpace(s.Root), "/")
		old := savedShare()
		if strings.HasPrefix(s.URL, "nfs://") {
			s.User = ""
			s.Password = ""
		}
		if old.URL == s.URL && old.User == s.User && s.Password == "" {
			s.Password = old.Password
		}
		items, err := s.browse(ctx, "")
		if err != nil {
			return nil, err
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		b, err := json.Marshal(s)
		if err == nil {
			err = saveSetting("music-share.json", b)
		}
		if err == nil && old != s {
			stopMusicSource("nas")
		}
		return items, err
	case "list":
		return listMusic(ctx, in)
	case "play":
		items, err := listMusic(ctx, in)
		if err != nil {
			return nil, err
		}
		queue := make([]musicItem, 0, len(items))
		index := -1
		for _, item := range items {
			if item.Folder {
				continue
			}
			if item.ID == in.ID {
				index = len(queue)
			}
			queue = append(queue, item)
		}
		if index < 0 {
			return nil, errors.New("曲目已变化，请刷新列表")
		}
		return true, playMusic(in.Source, queue, index)
	case "control":
		return true, controlMusic(in.Action, in.Offset)
	case "login":
		return startMusicLogin(ctx, in.Source, in.Method)
	case "poll", "cancel", "logout":
		return musicLogin(ctx, action, in.Source, in.ID)
	}
	return nil, errors.New("未知的音乐操作")
}

func listMusic(ctx context.Context, in musicRequest) ([]musicItem, error) {
	switch in.Source {
	case "nas":
		return savedShare().browse(ctx, in.Dir)
	case "radio":
		return radioStations(), nil
	case "netease", "qq":
		q := strings.TrimSpace(in.Query)
		if len(q) == 0 || len(q) > 256 {
			return nil, errors.New("请输入歌名或歌手")
		}
		return searchMusic(ctx, in.Source, q)
	}
	return nil, errors.New("未知的音乐来源")
}

func radioPlaylist(ctx context.Context, id string) (int64, []string, error) {
	address := "https://live.ximalaya.com/radio-first-page-app/live/" + id + "/64.m3u8"
	data, err := musicFetch(ctx, address, 128<<10)
	if err != nil {
		return 0, nil, err
	}
	var seq int64 = -1
	var tracks []string
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if n, ok := strings.CutPrefix(line, "#EXT-X-MEDIA-SEQUENCE:"); ok {
			seq, err = strconv.ParseInt(n, 10, 64)
			if err != nil {
				return 0, nil, err
			}
		}
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		u, err := url.Parse(line)
		if err != nil || !strings.HasSuffix(u.Host, ".xmcdn.com") || path.Ext(u.Path) != ".aac" || u.User != nil {
			return 0, nil, errors.New("直播格式不可用")
		}
		u.Scheme = "https"
		tracks = append(tracks, u.String())
	}
	if seq < 0 || len(tracks) == 0 {
		return 0, nil, errors.New("电台暂时停播")
	}
	return seq, tracks, nil
}

// Keep only one ADTS segment in RAM. Use the media sequence across sliding
// playlists so retries cannot repeat the beginning of a broadcast.
func streamRadio(ctx context.Context, w io.Writer, id string) error {
	var next int64 = -1
	last := time.Now()
	for time.Since(last) < 25*time.Second {
		seq, segments, err := radioPlaylist(ctx, id)
		if err == nil {
			if next < 0 || next < seq || next > seq+int64(len(segments)) {
				next = seq + int64(len(segments)) - 1
			}
			for next < seq+int64(len(segments)) {
				data, err := musicFetch(ctx, segments[next-seq], 1<<20)
				if err != nil || len(data) < 7 {
					break
				}
				if _, err = w.Write(data); err != nil {
					return err
				}
				if flush, ok := w.(http.Flusher); ok {
					flush.Flush()
				}
				next++
				last = time.Now()
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
	return errors.New("直播信号中断")
}

func musicFetch(ctx context.Context, link string, limit int64) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, link, nil)
	if err != nil {
		return nil, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, errors.New("连接电台失败")
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("电台返回 HTTP %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, limit))
}
