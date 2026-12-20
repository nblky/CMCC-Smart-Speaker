// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	speedtestHistoryFileName = "speedtest-history.json"
	maxSpeedtestHistory      = 20
	maxSpeedtestOutputBytes  = 32 << 10
)

var (
	speedtestCNBin = "/usr/bin/speedtest_cli_cn"
	iperf3Bin      = "/usr/bin/iperf3"
	iperf2Bin      = "/usr/bin/iperf"

	validSpeedtestHost = regexp.MustCompile(`^[a-zA-Z0-9._:\[\]-]+$`)
	ansiCSIRegex       = regexp.MustCompile(`\x1b\[[0-9;?]*[a-zA-Z]`)
	ansiOSCRegex       = regexp.MustCompile(`\x1b\][^\x07\x1b]*(\x07|\x1b\\)`)
	bitrateRegex       = regexp.MustCompile(`([0-9]+(?:\.[0-9]+)?)\s*([GMK]?)bits/sec`)
	iperfPingMsRegex   = regexp.MustCompile(`([0-9]+(?:\.[0-9]+)?)\s*ms`)
)

type speedtestStartReq struct {
	Tool      string `json:"tool"`
	Mode      string `json:"mode"`
	ServerURL string `json:"serverUrl"`
	Host      string `json:"host"`
	Port      int    `json:"port"`
	Duration  int    `json:"duration"`
	Parallel  int    `json:"parallel"`
	Protocol  string `json:"protocol"`
	Direction string `json:"direction"`
	OneOff    *bool  `json:"oneOff"`
}

type speedtestSummary struct {
	Server        string  `json:"server,omitempty"`
	ClientIP      string  `json:"clientIp,omitempty"`
	PingMs        float64 `json:"pingMs,omitempty"`
	JitterMs      float64 `json:"jitterMs,omitempty"`
	DownloadMbps  float64 `json:"downloadMbps,omitempty"`
	UploadMbps    float64 `json:"uploadMbps,omitempty"`
	BandwidthMbps float64 `json:"bandwidthMbps,omitempty"`
}

type speedtestTask struct {
	ID         string           `json:"id"`
	Tool       string           `json:"tool"`
	Mode       string           `json:"mode"`
	Target     string           `json:"target"`
	Command    string           `json:"command"`
	State      string           `json:"state"`
	StartedAt  int64            `json:"startedAt"`
	FinishedAt int64            `json:"finishedAt,omitempty"`
	ExitCode   int              `json:"exitCode"`
	Error      string           `json:"error,omitempty"`
	Summary    speedtestSummary `json:"summary"`
	Output     string           `json:"output"`
}

type speedtestManager struct {
	mu         sync.Mutex
	active     *speedtestTask
	cancel     context.CancelFunc
	history    []speedtestTask
	lineBuf    []byte
	outputHead []string
}

var speedtestMgr = &speedtestManager{}

func loadSpeedtestHistory() {
	var saved []speedtestTask
	if b, err := os.ReadFile(filepath.Join(configDir, speedtestHistoryFileName)); err == nil {
		if json.Unmarshal(b, &saved) == nil {
			if len(saved) > maxSpeedtestHistory {
				saved = saved[:maxSpeedtestHistory]
			}
			speedtestMgr.mu.Lock()
			speedtestMgr.history = saved
			speedtestMgr.mu.Unlock()
		}
	}
}

func (m *speedtestManager) persistHistoryLocked() {
	snap := make([]speedtestTask, len(m.history))
	copy(snap, m.history)
	if b, err := json.MarshalIndent(snap, "", "  "); err == nil {
		_ = saveSetting(speedtestHistoryFileName, append(b, '\n'))
	}
}

func (m *speedtestManager) clearHistory() error {
	m.mu.Lock()
	m.history = nil
	m.mu.Unlock()
	return saveSetting(speedtestHistoryFileName, []byte("[]\n"))
}

func (m *speedtestManager) statusPayload() map[string]any {
	m.mu.Lock()
	var activeCopy *speedtestTask
	if m.active != nil {
		cp := *m.active
		activeCopy = &cp
	}
	histCopy := make([]speedtestTask, len(m.history))
	copy(histCopy, m.history)
	m.mu.Unlock()

	return map[string]any{
		"tools": map[string]bool{
			"speedtest_cli_cn": speedtestToolAvailable(speedtestCNBin),
			"iperf3":           speedtestToolAvailable(iperf3Bin),
			"iperf":            speedtestToolAvailable(iperf2Bin),
		},
		"active":  activeCopy,
		"history": histCopy,
	}
}

func speedtestToolAvailable(bin string) bool {
	if bin == "" {
		return false
	}
	if filepath.IsAbs(bin) {
		info, err := os.Stat(bin)
		return err == nil && !info.IsDir()
	}
	_, err := exec.LookPath(bin)
	return err == nil
}

func buildSpeedtestArgs(req speedtestStartReq) (bin string, args []string, mode, target string, timeout time.Duration, err error) {
	tool := strings.TrimSpace(req.Tool)
	mode = strings.TrimSpace(req.Mode)
	if mode == "" {
		mode = "client"
	}
	proto := strings.TrimSpace(req.Protocol)
	if proto == "" {
		proto = "tcp"
	}
	dir := strings.TrimSpace(req.Direction)
	if dir == "" {
		dir = "upload"
	}
	dur := req.Duration
	if dur == 0 {
		dur = 10
	}
	par := req.Parallel
	if par == 0 {
		par = 1
	}

	switch tool {
	case "speedtest_cli_cn":
		bin = speedtestCNBin
		mode = "client"
		target = "auto"
		timeout = 120 * time.Second
		if uRaw := strings.TrimSpace(req.ServerURL); uRaw != "" {
			if strings.ContainsAny(uRaw, " \t\r\n") {
				return "", nil, "", "", 0, errors.New("invalid server URL")
			}
			u, perr := url.Parse(uRaw)
			if perr != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
				return "", nil, "", "", 0, errors.New("server URL must start with http:// or https://")
			}
			args = append(args, "-s", uRaw)
			target = uRaw
		}
		return bin, args, mode, target, timeout, nil

	case "iperf3":
		bin = iperf3Bin
		port := req.Port
		if port == 0 {
			port = 5201
		}
		if port < 1 || port > 65535 {
			return "", nil, "", "", 0, errors.New("port must be between 1 and 65535")
		}
		if mode == "server" {
			args = append(args, "-s", "-p", strconv.Itoa(port), "--forceflush")
			oneOff := req.OneOff == nil || *req.OneOff
			if oneOff {
				args = append(args, "-1")
			}
			return bin, args, mode, fmt.Sprintf("listen:%d", port), 180 * time.Second, nil
		}
		if mode != "client" {
			return "", nil, "", "", 0, errors.New("mode must be client or server")
		}
		host := strings.TrimSpace(req.Host)
		if host == "" || strings.HasPrefix(host, "-") || !validSpeedtestHost.MatchString(host) {
			return "", nil, "", "", 0, errors.New("invalid target host")
		}
		if dur < 1 || dur > 60 {
			return "", nil, "", "", 0, errors.New("duration must be 1..60 seconds")
		}
		if par < 1 || par > 8 {
			return "", nil, "", "", 0, errors.New("parallel streams must be 1..8")
		}
		if proto != "tcp" && proto != "udp" {
			return "", nil, "", "", 0, errors.New("protocol must be tcp or udp")
		}
		args = append(args, "-c", host, "-p", strconv.Itoa(port), "-t", strconv.Itoa(dur), "-P", strconv.Itoa(par), "--forceflush")
		if proto == "udp" {
			args = append(args, "-u")
		}
		switch dir {
		case "upload":
		case "download":
			args = append(args, "-R")
		case "bidir":
			args = append(args, "--bidir")
		default:
			return "", nil, "", "", 0, errors.New("invalid direction")
		}
		return bin, args, mode, fmt.Sprintf("%s:%d", host, port), time.Duration(dur+30) * time.Second, nil

	case "iperf":
		bin = iperf2Bin
		port := req.Port
		if port == 0 {
			port = 5001
		}
		if port < 1 || port > 65535 {
			return "", nil, "", "", 0, errors.New("port must be between 1 and 65535")
		}
		if proto != "tcp" && proto != "udp" {
			return "", nil, "", "", 0, errors.New("protocol must be tcp or udp")
		}
		if mode == "server" {
			args = append(args, "-s", "-p", strconv.Itoa(port), "-i", "1")
			if proto == "udp" {
				args = append(args, "-u")
			}
			return bin, args, mode, fmt.Sprintf("listen:%d", port), 180 * time.Second, nil
		}
		if mode != "client" {
			return "", nil, "", "", 0, errors.New("mode must be client or server")
		}
		host := strings.TrimSpace(req.Host)
		if host == "" || strings.HasPrefix(host, "-") || !validSpeedtestHost.MatchString(host) {
			return "", nil, "", "", 0, errors.New("invalid target host")
		}
		if dur < 1 || dur > 60 {
			return "", nil, "", "", 0, errors.New("duration must be 1..60 seconds")
		}
		if par < 1 || par > 8 {
			return "", nil, "", "", 0, errors.New("parallel streams must be 1..8")
		}
		args = append(args, "-c", host, "-p", strconv.Itoa(port), "-t", strconv.Itoa(dur), "-P", strconv.Itoa(par), "-i", "1")
		if proto == "udp" {
			args = append(args, "-u")
		}
		switch dir {
		case "upload":
		case "bidir":
			args = append(args, "-d")
		case "download":
			return "", nil, "", "", 0, errors.New("iperf (v2) 不支持单向下行(-R)，请选择上行/双向或改用 iperf3")
		default:
			return "", nil, "", "", 0, errors.New("invalid direction")
		}
		return bin, args, mode, fmt.Sprintf("%s:%d", host, port), time.Duration(dur+30) * time.Second, nil

	default:
		return "", nil, "", "", 0, errors.New("unsupported speedtest tool")
	}
}

func (m *speedtestManager) resetOutputLocked() {
	m.outputHead = nil
	m.lineBuf = m.lineBuf[:0]
}

func (m *speedtestManager) appendChunkLocked(raw string) string {
	clean := ansiOSCRegex.ReplaceAllString(raw, "")
	clean = ansiCSIRegex.ReplaceAllString(clean, "")
	clean = strings.ReplaceAll(clean, "\r\n", "\n")

	for i := 0; i < len(clean); i++ {
		ch := clean[i]
		switch ch {
		case '\n':
			m.outputHead = append(m.outputHead, string(m.lineBuf))
			m.lineBuf = m.lineBuf[:0]
		case '\r':
			m.lineBuf = m.lineBuf[:0]
		default:
			m.lineBuf = append(m.lineBuf, ch)
		}
	}

	var b strings.Builder
	for _, ln := range m.outputHead {
		b.WriteString(ln)
		b.WriteByte('\n')
	}
	b.Write(m.lineBuf)
	out := b.String()
	if len(out) > maxSpeedtestOutputBytes {
		out = out[len(out)-maxSpeedtestOutputBytes:]
		if idx := strings.IndexByte(out, '\n'); idx >= 0 && idx+1 < len(out) {
			out = out[idx+1:]
		}
	}
	return out
}

func parseBitrateMbps(line string) (float64, bool) {
	m := bitrateRegex.FindStringSubmatch(line)
	if len(m) != 3 {
		return 0, false
	}
	val, err := strconv.ParseFloat(m[1], 64)
	if err != nil {
		return 0, false
	}
	switch m[2] {
	case "G":
		val *= 1000
	case "M":
	case "K":
		val /= 1000
	case "":
		val /= 1_000_000
	}
	return float64(int(val*100+0.5)) / 100, true
}

func parseLeadingFloat(s string) float64 {
	fields := strings.Fields(strings.TrimSpace(s))
	if len(fields) == 0 {
		return 0
	}
	v, err := strconv.ParseFloat(fields[0], 64)
	if err != nil {
		return 0
	}
	return v
}

func parseSpeedtestCNOutput(out string) speedtestSummary {
	var sum speedtestSummary
	for _, rawLine := range strings.Split(out, "\n") {
		line := strings.TrimSpace(rawLine)
		if strings.HasPrefix(line, "服务器:") {
			sum.Server = strings.TrimSpace(strings.TrimPrefix(line, "服务器:"))
		} else if strings.HasPrefix(line, "你的IP:") {
			sum.ClientIP = strings.TrimSpace(strings.TrimPrefix(line, "你的IP:"))
		} else if strings.HasPrefix(line, "延迟:") {
			sum.PingMs = parseLeadingFloat(strings.TrimPrefix(line, "延迟:"))
		} else if strings.HasPrefix(line, "抖动:") {
			sum.JitterMs = parseLeadingFloat(strings.TrimPrefix(line, "抖动:"))
		} else if strings.HasPrefix(line, "下载速度:") {
			sum.DownloadMbps = parseLeadingFloat(strings.TrimPrefix(line, "下载速度:"))
		} else if strings.HasPrefix(line, "上传速度:") {
			sum.UploadMbps = parseLeadingFloat(strings.TrimPrefix(line, "上传速度:"))
		} else if strings.HasPrefix(line, "已选择:") && sum.Server == "" {
			sum.Server = strings.TrimSpace(strings.TrimPrefix(line, "已选择:"))
		}
	}
	return sum
}

func parseIperfOutput(tool, direction, out string) speedtestSummary {
	var sum speedtestSummary
	var senderMbps, receiverMbps, sumMbps, lastMbps float64
	for _, rawLine := range strings.Split(out, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		mbps, ok := parseBitrateMbps(line)
		if !ok {
			continue
		}
		lastMbps = mbps
		if strings.Contains(line, "[SUM]") {
			sumMbps = mbps
		}
		if strings.Contains(line, "sender") {
			senderMbps = mbps
		} else if strings.Contains(line, "receiver") {
			receiverMbps = mbps
		}
		if jm := iperfPingMsRegex.FindStringSubmatch(line); len(jm) == 2 {
			if v, err := strconv.ParseFloat(jm[1], 64); err == nil {
				sum.JitterMs = v
			}
		}
	}
	best := lastMbps
	if receiverMbps > 0 {
		best = receiverMbps
	} else if sumMbps > 0 {
		best = sumMbps
	} else if senderMbps > 0 {
		best = senderMbps
	}
	sum.BandwidthMbps = best
	switch direction {
	case "download":
		if receiverMbps > 0 {
			sum.DownloadMbps = receiverMbps
		} else {
			sum.DownloadMbps = best
		}
	case "bidir":
		sum.UploadMbps = senderMbps
		sum.DownloadMbps = receiverMbps
		if sum.DownloadMbps == 0 && sum.UploadMbps == 0 {
			sum.BandwidthMbps = best
		}
	default:
		if senderMbps > 0 {
			sum.UploadMbps = senderMbps
		} else {
			sum.UploadMbps = best
		}
	}
	return sum
}

func (m *speedtestManager) start(req speedtestStartReq) (map[string]any, error) {
	bin, args, mode, target, timeout, err := buildSpeedtestArgs(req)
	if err != nil {
		return nil, err
	}
	if !speedtestToolAvailable(bin) {
		return nil, fmt.Errorf("未找到测速工具 %s", bin)
	}

	m.mu.Lock()
	if m.active != nil && m.active.State == "running" {
		m.mu.Unlock()
		return nil, errors.New("已有测速任务正在运行，请等待完成或先停止")
	}

	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	cmdStr := bin
	if len(args) > 0 {
		cmdStr += " " + strings.Join(args, " ")
	}
	task := &speedtestTask{
		ID:        randomID()[:12],
		Tool:      req.Tool,
		Mode:      mode,
		Target:    target,
		Command:   cmdStr,
		State:     "running",
		StartedAt: time.Now().Unix(),
	}
	m.active = task
	m.cancel = cancel
	m.resetOutputLocked()
	m.mu.Unlock()

	go m.runProcess(ctx, cancel, task, bin, args, req.Direction)
	return m.statusPayload(), nil
}

func (m *speedtestManager) runProcess(ctx context.Context, cancel context.CancelFunc, task *speedtestTask, bin string, args []string, direction string) {
	defer cancel()

	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process != nil && cmd.Process.Pid > 0 {
			return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		}
		return nil
	}
	cmd.WaitDelay = 500 * time.Millisecond
	pr, pw := io.Pipe()
	cmd.Stdout = pw
	cmd.Stderr = pw

	if err := cmd.Start(); err != nil {
		_ = pw.Close()
		_ = pr.Close()
		m.finishTask(task, -1, "failed", err.Error(), direction)
		return
	}

	readDone := make(chan struct{})
	go func() {
		defer close(readDone)
		buf := make([]byte, 2048)
		for {
			n, err := pr.Read(buf)
			if n > 0 {
				m.mu.Lock()
				if m.active == task {
					task.Output = m.appendChunkLocked(string(buf[:n]))
				}
				m.mu.Unlock()
			}
			if err != nil {
				return
			}
		}
	}()

	waitErr := cmd.Wait()
	_ = pw.Close()
	<-readDone
	_ = pr.Close()

	state := "done"
	exitCode := 0
	errMsg := ""
	if waitErr != nil {
		if ctx.Err() == context.Canceled {
			state = "cancelled"
			exitCode = -1
		} else if ctx.Err() == context.DeadlineExceeded {
			state = "failed"
			exitCode = -1
			errMsg = "测速超时"
		} else {
			state = "failed"
			var exitErr *exec.ExitError
			if errors.As(waitErr, &exitErr) {
				exitCode = exitErr.ExitCode()
			} else {
				exitCode = -1
			}
			errMsg = waitErr.Error()
		}
	}
	m.finishTask(task, exitCode, state, errMsg, direction)
}

func (m *speedtestManager) finishTask(task *speedtestTask, exitCode int, state, errMsg, direction string) {
	m.mu.Lock()
	task.FinishedAt = time.Now().Unix()
	task.ExitCode = exitCode
	task.State = state
	task.Error = errMsg
	if task.Tool == "speedtest_cli_cn" {
		task.Summary = parseSpeedtestCNOutput(task.Output)
	} else {
		task.Summary = parseIperfOutput(task.Tool, direction, task.Output)
	}
	cp := *task
	m.history = append([]speedtestTask{cp}, m.history...)
	if len(m.history) > maxSpeedtestHistory {
		m.history = m.history[:maxSpeedtestHistory]
	}
	if m.active == task {
		m.cancel = nil
	}
	m.persistHistoryLocked()
	m.mu.Unlock()
}

func (m *speedtestManager) stop() map[string]any {
	m.mu.Lock()
	cancel := m.cancel
	m.mu.Unlock()
	if cancel != nil {
		cancel()
		time.Sleep(150 * time.Millisecond)
	}
	return m.statusPayload()
}

func s1SpeedtestGetRoute(w http.ResponseWriter, r *http.Request) {
	reply(w, 200, speedtestMgr.statusPayload())
}

func s1SpeedtestStartRoute(w http.ResponseWriter, r *http.Request) {
	if model != "CMCC-S1" {
		fail(w, 404, "speedtest unavailable")
		return
	}
	if !strings.HasPrefix(strings.ToLower(r.Header.Get("Content-Type")), "application/json") {
		fail(w, 415, "JSON required")
		return
	}
	var req speedtestStartReq
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&req); err != nil {
		fail(w, 400, "invalid JSON")
		return
	}
	res, err := speedtestMgr.start(req)
	if err != nil {
		status := 400
		if strings.Contains(err.Error(), "正在运行") {
			status = 409
		}
		fail(w, status, err.Error())
		return
	}
	reply(w, 200, res)
}

func s1SpeedtestStopRoute(w http.ResponseWriter, r *http.Request) {
	if model != "CMCC-S1" {
		fail(w, 404, "speedtest unavailable")
		return
	}
	reply(w, 200, speedtestMgr.stop())
}

func s1SpeedtestClearRoute(w http.ResponseWriter, r *http.Request) {
	if model != "CMCC-S1" {
		fail(w, 404, "speedtest unavailable")
		return
	}
	if err := speedtestMgr.clearHistory(); err != nil {
		fail(w, 500, err.Error())
		return
	}
	reply(w, 200, speedtestMgr.statusPayload())
}
