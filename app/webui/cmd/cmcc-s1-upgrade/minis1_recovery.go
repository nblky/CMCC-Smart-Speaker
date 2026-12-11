// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"cmcc-sl1/webui/internal/s1upgrade"
)

const miniS1RecoveryAddress = "192.168.78.1"

func serveMiniS1Recovery() error {
	if !s1upgrade.KernelOption(s1upgrade.MiniS1RecoveryMode) || s1upgrade.KernelOption("cmcc_mini_s1_recovery_test=1") {
		return errors.New("USB firmware upload requires the MINI-S1 NAND recovery")
	}
	requested, err := s1upgrade.MiniS1RecoveryRequested()
	id := s1upgrade.Read(filepath.Join(s1upgrade.MiniS1StagedPath, "pending"))
	if err != nil || !requested || len(id) != 64 {
		return errors.New("no confirmed MINI-S1 firmware upgrade")
	}
	key, err := os.ReadFile(s1upgrade.MiniS1PublicKey)
	if err != nil {
		return err
	}
	listener, err := net.Listen("tcp4", miniS1RecoveryAddress+":80")
	if err != nil {
		return err
	}
	defer listener.Close()
	completed := make(chan struct{})
	server := &http.Server{
		Handler:           miniS1RecoveryPage(id, key, installPackage, cancelMiniS1Recovery, completed),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       5 * time.Minute,
	}
	result := make(chan error, 1)
	go func() { result <- server.Serve(listener) }()
	select {
	case err := <-result:
		return err
	case <-completed:
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = server.Shutdown(ctx)
		return nil
	}
}

func cancelMiniS1Recovery() error {
	dir := s1upgrade.MiniS1StagedPath
	if _, err := os.Stat(filepath.Join(dir, "writing")); !errors.Is(err, os.ErrNotExist) {
		return errors.New("已经开始写入，请重新上传同一个固件包完成恢复")
	}
	if err := s1upgrade.SetMiniS1RecoveryRequest(false); err != nil {
		return err
	}
	for _, filename := range []string{"pending", "package.tar.gz"} {
		if err := os.Remove(filepath.Join(dir, filename)); err != nil && !errors.Is(err, os.ErrNotExist) {
			fmt.Fprintln(os.Stderr, err)
		}
	}
	return nil
}

func miniS1RecoveryPage(id string, key []byte, install func(bool, string) error, cancel func() error, completed chan<- struct{}) http.Handler {
	var upload sync.Mutex
	finished := false
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, miniS1RecoveryHTML)
	})
	mux.HandleFunc("POST /upgrade", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-CMCC-Recovery") != "1" || r.Header.Get("Content-Type") != "application/octet-stream" {
			http.Error(w, "请选择签名固件包。", http.StatusUnsupportedMediaType)
			return
		}
		if r.ContentLength <= 0 || r.ContentLength > s1upgrade.MiniS1RAMUploadLimit {
			http.Error(w, "固件包大小超出可用内存。", http.StatusRequestEntityTooLarge)
			return
		}
		if !upload.TryLock() {
			http.Error(w, "已有固件升级正在进行。", http.StatusConflict)
			return
		}
		defer upload.Unlock()
		if finished {
			http.Error(w, "正在重启。", http.StatusConflict)
			return
		}
		if err := receiveMiniS1RecoveryPackage(w, r, id, key, install); err != nil {
			fmt.Fprintln(os.Stderr, err)
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		_, _ = io.WriteString(w, "固件已写入并通过回读校验，正在重启。")
		finished = true
		close(completed)
	})
	mux.HandleFunc("POST /cancel", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-CMCC-Recovery") != "1" {
			http.Error(w, "请在 USB 恢复页面取消。", http.StatusForbidden)
			return
		}
		if !upload.TryLock() {
			http.Error(w, "已有固件升级正在进行。", http.StatusConflict)
			return
		}
		defer upload.Unlock()
		if finished {
			http.Error(w, "正在重启。", http.StatusConflict)
			return
		}
		if err := cancel(); err != nil {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		_, _ = io.WriteString(w, "已取消升级，正在重启。")
		finished = true
		close(completed)
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != miniS1RecoveryAddress && r.Host != miniS1RecoveryAddress+":80" {
			http.Error(w, "Use the USB recovery address.", http.StatusForbidden)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Frame-Options", "DENY")
		mux.ServeHTTP(w, r)
	})
}

func receiveMiniS1RecoveryPackage(w http.ResponseWriter, r *http.Request, id string, key []byte, install func(bool, string) error) error {
	file, err := os.CreateTemp("/tmp", "minis1-upgrade-*.tar.gz")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	defer file.Close()
	body := http.MaxBytesReader(w, r.Body, s1upgrade.MiniS1RAMUploadLimit)
	defer body.Close()
	p, err := s1upgrade.OpenMiniS1(io.TeeReader(body, file), key)
	if err != nil {
		return err
	}
	if p.Manifest.ID != id {
		return errors.New("请选择在系统页面确认的同一个固件包")
	}
	if err := p.Walk(nil, nil); err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	return install(true, file.Name())
}

const miniS1RecoveryHTML = `<!doctype html>
<html lang="zh-CN"><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>MINI-S1 固件恢复</title>
<style>body {font: 16px/1.6 system-ui; max-width: 34rem; margin: 4rem auto; padding: 0 1rem} input,button {font: inherit} button {display: block; margin-top: 1rem}</style>
<main><h1>MINI-S1 固件恢复</h1>
<p>请选择刚才在系统页面确认的固件包。写入期间请保持供电和 Micro‑USB 连接。</p>
<form><label for="firmware">签名固件包</label><br><input id="firmware" type="file" accept=".tar.gz,.tgz" required>
<button>上传并安装</button></form><button type="button" id="cancel">取消并重启</button><p role="status" id="status"></p></main>
<script>
const form = document.querySelector('form');
const file = document.querySelector('#firmware');
const button = form.querySelector('button');
const cancel = document.querySelector('#cancel');
const status = document.querySelector('#status');
form.onsubmit = async (event) => {
  event.preventDefault();
  file.disabled = button.disabled = cancel.disabled = true;
  status.textContent = '正在上传、校验并写入固件…';
  try {
    const response = await fetch('/upgrade', {method: 'POST', headers: {
      'Content-Type': 'application/octet-stream', 'X-CMCC-Recovery': '1'}, body: file.files[0]});
    status.textContent = await response.text();
    if (response.ok) return;
  } catch {
    status.textContent = 'USB 连接中断。请重新打开恢复页面查看。';
  }
  file.disabled = button.disabled = cancel.disabled = false;
};
cancel.onclick = async () => {
  file.disabled = button.disabled = cancel.disabled = true;
  try {
    const response = await fetch('/cancel', {method: 'POST', headers: {'X-CMCC-Recovery': '1'}});
    status.textContent = await response.text();
    if (response.ok) return;
  } catch {
    status.textContent = 'USB 连接中断。请重新打开恢复页面查看。';
  }
  file.disabled = button.disabled = cancel.disabled = false;
};
</script></html>`
