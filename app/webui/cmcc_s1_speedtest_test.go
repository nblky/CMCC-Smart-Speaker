// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func setupTestSpeedtestEnv(t *testing.T) string {
	t.Helper()
	tmp := t.TempDir()
	origModel := model
	origConfig := configDir
	origAvail := storageUnavailable
	origAuth := webAuth
	origCN := speedtestCNBin
	origI3 := iperf3Bin
	origI2 := iperf2Bin
	origMgr := speedtestMgr

	model = "CMCC-S1"
	configDir = tmp
	storageUnavailable = false
	webAuth = loginConfig{Scope: "off"}
	speedtestMgr = &speedtestManager{}

	t.Cleanup(func() {
		speedtestMgr.stop()
		model = origModel
		configDir = origConfig
		storageUnavailable = origAvail
		webAuth = origAuth
		speedtestCNBin = origCN
		iperf3Bin = origI3
		iperf2Bin = origI2
		speedtestMgr = origMgr
	})
	return tmp
}

func TestBuildSpeedtestArgsAndValidation(t *testing.T) {
	setupTestSpeedtestEnv(t)

	bin, args, mode, target, _, err := buildSpeedtestArgs(speedtestStartReq{
		Tool:      "speedtest_cli_cn",
		ServerURL: "https://test.ustc.edu.cn",
	})
	if err != nil || bin != speedtestCNBin || mode != "client" || target != "https://test.ustc.edu.cn" ||
		!reflect.DeepEqual(args, []string{"-s", "https://test.ustc.edu.cn"}) {
		t.Fatalf("unexpected speedtest_cli_cn args: bin=%q args=%v err=%v", bin, args, err)
	}

	bin, args, mode, target, _, err = buildSpeedtestArgs(speedtestStartReq{
		Tool:      "iperf3",
		Mode:      "client",
		Host:      "10.1.20.1",
		Port:      5201,
		Duration:  15,
		Parallel:  4,
		Protocol:  "tcp",
		Direction: "download",
	})
	wantI3 := []string{"-c", "10.1.20.1", "-p", "5201", "-t", "15", "-P", "4", "--forceflush", "-R"}
	if err != nil || bin != iperf3Bin || mode != "client" || target != "10.1.20.1:5201" || !reflect.DeepEqual(args, wantI3) {
		t.Fatalf("unexpected iperf3 client args: bin=%q args=%v err=%v", bin, args, err)
	}

	_, argsS, modeS, _, _, err := buildSpeedtestArgs(speedtestStartReq{Tool: "iperf3", Mode: "server"})
	if err != nil || modeS != "server" || !reflect.DeepEqual(argsS, []string{"-s", "-p", "5201", "--forceflush", "-1"}) {
		t.Fatalf("unexpected iperf3 server args: %v err=%v", argsS, err)
	}

	_, argsI2, _, _, _, err := buildSpeedtestArgs(speedtestStartReq{
		Tool:      "iperf",
		Mode:      "client",
		Host:      "10.1.20.1",
		Protocol:  "udp",
		Direction: "bidir",
	})
	if err != nil || !reflect.DeepEqual(argsI2, []string{"-c", "10.1.20.1", "-p", "5001", "-t", "10", "-P", "1", "-i", "1", "-u", "-d"}) {
		t.Fatalf("unexpected iperf v2 args: %v err=%v", argsI2, err)
	}

	for _, bad := range []speedtestStartReq{
		{Tool: "unknown"},
		{Tool: "speedtest_cli_cn", ServerURL: "file:///etc/passwd"},
		{Tool: "iperf3", Host: "-evil;rm"},
		{Tool: "iperf3", Host: "10.1.20.1", Port: 70000},
		{Tool: "iperf", Host: "10.1.20.1", Direction: "download"},
	} {
		if _, _, _, _, _, err := buildSpeedtestArgs(bad); err == nil {
			t.Fatalf("expected validation error for %+v", bad)
		}
	}
}

func TestSpeedtestOutputParsers(t *testing.T) {
	cnOut := `
正在检测服务器延迟...
已选择: 中国科学技术大学 (延迟: 18.42 ms)
服务器:         中国科学技术大学 (https://test.ustc.edu.cn)
你的IP:         202.141.160.1
延迟:          18.42 ms
抖动:          1.25 ms
下载速度:       284.50 Mbps
上传速度:       92.15 Mbps
`
	sumCN := parseSpeedtestCNOutput(cnOut)
	if sumCN.PingMs != 18.42 || sumCN.JitterMs != 1.25 || sumCN.DownloadMbps != 284.50 || sumCN.UploadMbps != 92.15 {
		t.Fatalf("unexpected speedtest_cli_cn summary: %+v", sumCN)
	}

	i3Out := `
[  5]   0.00-10.00  sec  1.10 GBytes   945 Mbits/sec    0             sender
[  5]   0.00-10.00  sec  1.09 GBytes   940 Mbits/sec                  receiver
`
	sumI3 := parseIperfOutput("iperf3", "download", i3Out)
	if sumI3.DownloadMbps != 940 || sumI3.BandwidthMbps != 940 {
		t.Fatalf("unexpected iperf3 summary: %+v", sumI3)
	}

	i2Out := "[SUM]  0.0-10.0 sec  1.25 GBytes  1.07 Gbits/sec\n"
	sumI2 := parseIperfOutput("iperf", "upload", i2Out)
	if sumI2.UploadMbps != 1070 {
		t.Fatalf("unexpected iperf2 summary: %+v", sumI2)
	}
}

func TestSpeedtestLiveExecutionStopAndRoutes(t *testing.T) {
	tmp := setupTestSpeedtestEnv(t)

	// Fake speedtest_cli_cn binary that prints ANSI/CR progress then summary, or sleeps on special server URL.
	fakeBin := filepath.Join(tmp, "fake_speedtest.sh")
	script := `#!/bin/sh
if [ "$2" = "https://slow.example" ]; then
  echo "running slow test"
  sleep 5
  exit 0
fi
printf "\033[32mprogress 50%%\rprogress 100%%\033[0m\n"
echo "服务器: 测试节点 (https://test.ustc.edu.cn)"
echo "你的IP: 10.1.20.20"
echo "延迟: 12.34 ms"
echo "抖动: 0.56 ms"
echo "下载速度: 123.45 Mbps"
echo "上传速度: 45.67 Mbps"
`
	if err := os.WriteFile(fakeBin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	speedtestCNBin = fakeBin

	// 1. Run quick test via POST /api/speedtest-start
	reqStart := withLocalAddr(httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/speedtest-start",
		strings.NewReader(`{"tool":"speedtest_cli_cn"}`)))
	reqStart.Header.Set("Content-Type", "application/json")
	reqStart.Header.Set("X-CMCC-Request", "1")
	recStart := httptest.NewRecorder()
	serve(recStart, reqStart)
	if recStart.Code != 200 {
		t.Fatalf("POST /api/speedtest-start failed: %d %s", recStart.Code, recStart.Body.String())
	}

	type snapPayload struct {
		Tools   map[string]bool `json:"tools"`
		Active  *speedtestTask  `json:"active"`
		History []speedtestTask `json:"history"`
	}
	var snap snapPayload
	for i := 0; i < 40; i++ {
		reqGet := withLocalAddr(httptest.NewRequest(http.MethodGet, "http://127.0.0.1/api/speedtest", nil))
		recGet := httptest.NewRecorder()
		serve(recGet, reqGet)
		if recGet.Code != 200 {
			t.Fatalf("GET /api/speedtest = %d", recGet.Code)
		}
		snap = snapPayload{}
		_ = json.Unmarshal(recGet.Body.Bytes(), &snap)
		if snap.Active != nil && snap.Active.State == "done" {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if snap.Active == nil || snap.Active.State != "done" || snap.Active.Summary.DownloadMbps != 123.45 {
		t.Fatalf("unexpected completed task: %+v", snap.Active)
	}
	if strings.Contains(snap.Active.Output, "\x1b") || strings.Contains(snap.Active.Output, "progress 50%") {
		t.Fatalf("expected ANSI and overwritten CR progress stripped: %q", snap.Active.Output)
	}

	// 2. Start slow task then cancel via POST /api/speedtest-stop
	reqSlow := withLocalAddr(httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/speedtest-start",
		strings.NewReader(`{"tool":"speedtest_cli_cn","serverUrl":"https://slow.example"}`)))
	reqSlow.Header.Set("Content-Type", "application/json")
	reqSlow.Header.Set("X-CMCC-Request", "1")
	recSlow := httptest.NewRecorder()
	serve(recSlow, reqSlow)
	if recSlow.Code != 200 {
		t.Fatalf("slow start failed: %d", recSlow.Code)
	}
	time.Sleep(80 * time.Millisecond)

	reqStop := withLocalAddr(httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/speedtest-stop", strings.NewReader(`{}`)))
	reqStop.Header.Set("Content-Type", "application/json")
	reqStop.Header.Set("X-CMCC-Request", "1")
	recStop := httptest.NewRecorder()
	serve(recStop, reqStop)
	if recStop.Code != 200 {
		t.Fatalf("stop failed: %d", recStop.Code)
	}
	for i := 0; i < 30; i++ {
		snap = snapPayload{}
		_ = json.Unmarshal(recStop.Body.Bytes(), &snap)
		if snap.Active != nil && snap.Active.State == "cancelled" {
			break
		}
		time.Sleep(40 * time.Millisecond)
		reqGet := withLocalAddr(httptest.NewRequest(http.MethodGet, "http://127.0.0.1/api/speedtest", nil))
		recGet := httptest.NewRecorder()
		serve(recGet, reqGet)
		recStop = recGet
	}
	if snap.Active == nil || snap.Active.State != "cancelled" {
		t.Fatalf("expected cancelled state, got %+v", snap.Active)
	}

	// 3. Clear history
	reqClear := withLocalAddr(httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/speedtest-clear", strings.NewReader(`{}`)))
	reqClear.Header.Set("Content-Type", "application/json")
	reqClear.Header.Set("X-CMCC-Request", "1")
	recClear := httptest.NewRecorder()
	serve(recClear, reqClear)
	if recClear.Code != 200 {
		t.Fatalf("clear failed: %d", recClear.Code)
	}
	_ = json.Unmarshal(recClear.Body.Bytes(), &snap)
	if len(snap.History) != 0 {
		t.Fatalf("expected empty history after clear, got %d", len(snap.History))
	}
}
