// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
)

type fakeAudioPlayer struct {
	mu      sync.Mutex
	chunks  [][]byte
	ducks   []bool
	finished bool
	aborted atomic.Bool
}

func (f *fakeAudioPlayer) Write(chunk []byte) error {
	f.mu.Lock()
	cp := append([]byte(nil), chunk...)
	f.chunks = append(f.chunks, cp)
	f.mu.Unlock()
	return nil
}

func (f *fakeAudioPlayer) SetDuck(duck bool) {
	f.mu.Lock()
	f.ducks = append(f.ducks, duck)
	f.mu.Unlock()
}

func (f *fakeAudioPlayer) DrainUntilUnixMilli() int64 {
	return 0
}

func (f *fakeAudioPlayer) Finish(ctx context.Context) error {
	f.mu.Lock()
	f.finished = true
	f.mu.Unlock()
	return nil
}

func (f *fakeAudioPlayer) Abort() {
	f.aborted.Store(true)
}

func (f *fakeAudioPlayer) totalBytes() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.chunks {
		n += len(c)
	}
	return n
}

func setupTestAssistantEnv(t *testing.T) (*assistantManager, string) {
	t.Helper()
	tmp := t.TempDir()
	origModel := model
	origConfigDir := configDir
	origAvail := storageUnavailable
	origFlag := assistantFlagFile
	origMgr := aiAssistant
	origHTTP := assistantHTTPClient
	origPlayer := newAudioPlayerFunc
	origWebAuth := webAuth

	model = "CMCC-S1"
	configDir = tmp
	storageUnavailable = false
	assistantFlagFile = filepath.Join(tmp, "cloud.active")
	webAuth = loginConfig{Scope: "off"}
	mgr := newAssistantManager()
	aiAssistant = mgr

	t.Cleanup(func() {
		mgr.stopSession("cleanup")
		model = origModel
		configDir = origConfigDir
		storageUnavailable = origAvail
		assistantFlagFile = origFlag
		aiAssistant = origMgr
		assistantHTTPClient = origHTTP
		newAudioPlayerFunc = origPlayer
		webAuth = origWebAuth
	})
	return mgr, tmp
}

func TestAssistantConfigPersistenceAndMasking(t *testing.T) {
	mgr, tmp := setupTestAssistantEnv(t)

	pBailian := assistantProviderBailian
	blKey := "sk-bailian-secret-998877"
	blModel := "qwen4-max"
	_, err := mgr.updateConfig(assistantConfigPatch{
		Provider: &pBailian,
		Bailian: &struct {
			APIKey      *string `json:"apiKey"`
			ClearAPIKey bool    `json:"clearApiKey"`
			WorkspaceID *string `json:"workspaceId"`
			BaseURL     *string `json:"baseUrl"`
			WSURL       *string `json:"wsUrl"`
			Model       *string `json:"model"`
			ASRModel    *string `json:"asrModel"`
			TTSModel    *string `json:"ttsModel"`
			TTSVoice    *string `json:"ttsVoice"`
		}{
			APIKey: &blKey,
			Model:  &blModel,
		},
	})
	if err != nil {
		t.Fatalf("updateConfig error: %v", err)
	}
	if !exists(filepath.Join(tmp, "cloud.active")) {
		t.Fatal("expected cloud.active flag file to be created")
	}

	// Empty key in subsequent update must keep existing secret intact.
	empty := ""
	blVoice := "longxiaochun"
	payload, err := mgr.updateConfig(assistantConfigPatch{
		Bailian: &struct {
			APIKey      *string `json:"apiKey"`
			ClearAPIKey bool    `json:"clearApiKey"`
			WorkspaceID *string `json:"workspaceId"`
			BaseURL     *string `json:"baseUrl"`
			WSURL       *string `json:"wsUrl"`
			Model       *string `json:"model"`
			ASRModel    *string `json:"asrModel"`
			TTSModel    *string `json:"ttsModel"`
			TTSVoice    *string `json:"ttsVoice"`
		}{
			APIKey:   &empty,
			TTSVoice: &blVoice,
		},
	})
	if err != nil {
		t.Fatalf("updateConfig keep key error: %v", err)
	}
	if mgr.configCopy().Bailian.APIKey != blKey {
		t.Fatalf("expected saved key to be preserved, got %q", mgr.configCopy().Bailian.APIKey)
	}
	rawJSON, _ := json.Marshal(payload)
	if strings.Contains(string(rawJSON), blKey) {
		t.Fatalf("masked payload leaked plaintext API key: %s", rawJSON)
	}
	if !strings.Contains(string(rawJSON), `"apiKeyMask":"sk-****8877"`) {
		t.Fatalf("expected masked preview in payload: %s", rawJSON)
	}

	// Switching back to HA removes cloud.active flag file.
	pHA := assistantProviderHA
	if _, err := mgr.updateConfig(assistantConfigPatch{Provider: &pHA}); err != nil {
		t.Fatalf("switch back to HA error: %v", err)
	}
	if exists(filepath.Join(tmp, "cloud.active")) {
		t.Fatal("expected cloud.active flag file to be removed in HA mode")
	}

	// Reload from disk preserves saved Bailian key.
	mgr2 := newAssistantManager()
	mgr2.loadFromDisk()
	if mgr2.configCopy().Bailian.APIKey != blKey || mgr2.configCopy().Bailian.TTSVoice != blVoice {
		t.Fatalf("reloaded config mismatch: %+v", mgr2.configCopy().Bailian)
	}
}

func TestSemanticBargeInAndSentenceChunker(t *testing.T) {
	back := defaultAIAssistantConfig().BackchannelWords
	cases := []struct {
		text string
		want bargeInDecision
	}{
		{"", bargeInIgnore},
		{"嗯", bargeInIgnore},
		{"好的。", bargeInIgnore},
		{"嗯嗯嗯！", bargeInIgnore},
		{"停止播报", bargeInStop},
		{"别说了", bargeInStop},
		{"换一首歌听", bargeInInterrupt},
		{"今天上海天气怎么样？", bargeInInterrupt},
		{"啊？", bargeInIgnore},
		{"谁", bargeInAmbiguous},
	}
	for _, tc := range cases {
		got := evaluateSemanticBargeIn(tc.text, back)
		if got != tc.want {
			t.Errorf("evaluateSemanticBargeIn(%q) = %v, want %v", tc.text, got, tc.want)
		}
	}

	var ch textSentenceChunker
	var chunks []string
	for _, tok := range []string{"今天", "天气", "真不错，", "适合出门", "散步！", "记得带伞"} {
		chunks = append(chunks, ch.Push(tok)...)
	}
	if tail := ch.Flush(); tail != "" {
		chunks = append(chunks, tail)
	}
	if len(chunks) < 2 || strings.Join(chunks, "") != "今天天气真不错，适合出门散步！记得带伞" {
		t.Fatalf("unexpected sentence chunks: %v", chunks)
	}

	wav := encodePCM16WAV([]byte{1, 2, 3, 4}, 16000)
	if len(wav) != 48 || string(wav[0:4]) != "RIFF" || string(wav[8:12]) != "WAVE" {
		t.Fatalf("invalid WAV header")
	}
	if binary.LittleEndian.Uint32(wav[24:28]) != 16000 || binary.LittleEndian.Uint32(wav[40:44]) != 4 {
		t.Fatalf("unexpected WAV rate/size fields")
	}
}

func TestLingxinAuthAndMonotonicTaskID(t *testing.T) {
	mgr, _ := setupTestAssistantEnv(t)
	now := time.UnixMilli(1760000123456)
	hdr := lingxinAuthHeaders("app123", "secretKey!", "SN0001", now)

	expectedStr := "app_id=app123&sn=SN0001&timestamp=1760000123456"
	mac := hmac.New(sha1.New, []byte("secretKey!"))
	mac.Write([]byte(expectedStr))
	wantSig := base64.StdEncoding.EncodeToString(mac.Sum(nil))
	if gotSig := hdr["signature"]; len(gotSig) != 1 || gotSig[0] != wantSig {
		t.Fatalf("signature mismatch: got %v want %q", gotSig, wantSig)
	}

	id1, _, _, err := mgr.nextLingxinTaskID("SN0001", true)
	if err != nil || id1 != "SN0001^1^1" {
		t.Fatalf("first task_id = %q, err=%v", id1, err)
	}
	id2, _, _, err := mgr.nextLingxinTaskID("SN0001", false)
	if err != nil || id2 != "SN0001^1^2" {
		t.Fatalf("second task_id = %q, err=%v", id2, err)
	}

	mgr2 := newAssistantManager()
	mgr2.loadFromDisk()
	id3, _, _, err := mgr2.nextLingxinTaskID("SN0001", true)
	if err != nil || id3 != "SN0001^2^1" {
		t.Fatalf("reloaded next session task_id = %q, err=%v", id3, err)
	}
}

func TestBailianStreamingTurnMock(t *testing.T) {
	mgr, _ := setupTestAssistantEnv(t)
	var player *fakeAudioPlayer
	newAudioPlayerFunc = func(format string) audioOutput {
		player = &fakeAudioPlayer{}
		return player
	}

	var ttsTexts []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/compatible-mode/v1/chat/completions":
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"你好，这是来自Qwen4的\"}}]}\n\n")
			_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"流式测试回答。\"}}]}\n\n")
			_, _ = io.WriteString(w, "data: [DONE]\n\n")
		case "/api-ws/v1/inference":
			ws, err := websocket.Accept(w, r, nil)
			if err != nil {
				return
			}
			defer ws.Close(websocket.StatusNormalClosure, "")
			_, data, err := ws.Read(r.Context())
			if err != nil {
				return
			}
			var runMsg struct {
				Header struct {
					TaskID string `json:"task_id"`
				} `json:"header"`
			}
			_ = json.Unmarshal(data, &runMsg)
			started, _ := json.Marshal(map[string]any{
				"header": map[string]any{"event": "task-started", "task_id": runMsg.Header.TaskID},
			})
			_ = ws.Write(r.Context(), websocket.MessageText, started)
			for {
				_, msgRaw, err := ws.Read(r.Context())
				if err != nil {
					return
				}
				var cmd struct {
					Header struct {
						Action string `json:"action"`
					} `json:"header"`
					Payload struct {
						Input struct {
							Text string `json:"text"`
						} `json:"input"`
					} `json:"payload"`
				}
				_ = json.Unmarshal(msgRaw, &cmd)
				if cmd.Header.Action == "continue-task" {
					ttsTexts = append(ttsTexts, cmd.Payload.Input.Text)
					_ = ws.Write(r.Context(), websocket.MessageBinary, bytes.Repeat([]byte{0x11, 0x22}, 128))
				} else if cmd.Header.Action == "finish-task" {
					fin, _ := json.Marshal(map[string]any{
						"header": map[string]any{"event": "task-finished", "task_id": runMsg.Header.TaskID},
					})
					_ = ws.Write(r.Context(), websocket.MessageText, fin)
					return
				}
			}
		}
	}))
	defer srv.Close()

	cfg := defaultAIAssistantConfig()
	cfg.Provider = assistantProviderBailian
	cfg.Bailian.APIKey = "sk-test-bailian"
	cfg.Bailian.BaseURL = srv.URL + "/compatible-mode/v1"
	cfg.Bailian.WSURL = "ws" + strings.TrimPrefix(srv.URL, "http") + "/api-ws/v1/inference"
	cfg.Bailian.Model = "qwen4-max"

	_, err := mgr.executeBailianTurn(context.Background(), cfg, "测试一下")
	if err != nil {
		t.Fatalf("executeBailianTurn error: %v", err)
	}
	if len(ttsTexts) == 0 || !strings.Contains(strings.Join(ttsTexts, ""), "Qwen4") {
		t.Fatalf("unexpected TTS texts: %v", ttsTexts)
	}
	if player == nil || !player.finished || player.totalBytes() == 0 {
		t.Fatalf("expected PCM audio output to play and finish cleanly")
	}
	if len(mgr.history) != 2 || mgr.history[1].Model != "qwen4-max" {
		t.Fatalf("unexpected history: %+v", mgr.history)
	}
}

func TestDeepSeekDuckRestoreAndInterruptMock(t *testing.T) {
	mgr, _ := setupTestAssistantEnv(t)
	var playerMu sync.Mutex
	var player *fakeAudioPlayer
	newAudioPlayerFunc = func(format string) audioOutput {
		playerMu.Lock()
		player = &fakeAudioPlayer{}
		p := player
		playerMu.Unlock()
		return p
	}

	var asrCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/tools/asr":
			n := asrCalls.Add(1)
			if n == 1 {
				_, _ = io.WriteString(w, `{"text":"嗯"}`)
			} else {
				_, _ = io.WriteString(w, `{"text":"换个话题聊聊"}`)
			}
		case "/chat/completions":
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"这是一段较长的回复，用来测试语义打断。\"}}]}\n\n")
			select {
			case <-r.Context().Done():
				return
			case <-time.After(3 * time.Second):
			}
			_, _ = io.WriteString(w, "data: [DONE]\n\n")
		case "/v1/tools/tts":
			ws, err := websocket.Accept(w, r, nil)
			if err != nil {
				return
			}
			defer ws.Close(websocket.StatusNormalClosure, "")
			for {
				_, _, err := ws.Read(r.Context())
				if err != nil {
					return
				}
				_ = ws.Write(r.Context(), websocket.MessageBinary, make([]byte, 256))
			}
		}
	}))
	defer srv.Close()

	mgr.tapMu.Lock()
	mgr.tapConnected = true
	mgr.tapMu.Unlock()

	cfg := defaultAIAssistantConfig()
	cfg.Provider = assistantProviderDeepSeek
	cfg.DeepSeek.APIKey = "sk-ds-test"
	cfg.DeepSeek.BaseURL = srv.URL
	cfg.DeepSeek.FastJudge = false

	// Push simulated speech bursts into the tap hub concurrently.
	go func() {
		loud := make([]byte, pcmFrameBytes)
		quiet := make([]byte, pcmFrameBytes)
		for i := 0; i < pcmFrameBytes; i += 2 {
			binary.LittleEndian.PutUint16(loud[i:i+2], uint16(8000))
		}
		time.Sleep(120 * time.Millisecond)
		// 1) Backchannel ("嗯") -> soft duck then restore
		for i := 0; i < 22; i++ {
			mgr.ingestPCMFrame(loud)
			time.Sleep(3 * time.Millisecond)
		}
		for i := 0; i < 38; i++ {
			mgr.ingestPCMFrame(quiet)
			time.Sleep(2 * time.Millisecond)
		}
		time.Sleep(120 * time.Millisecond)
		// 2) Real semantic interruption ("换个话题聊聊") -> hard interrupt
		for i := 0; i < 22; i++ {
			mgr.ingestPCMFrame(loud)
			time.Sleep(3 * time.Millisecond)
		}
		for i := 0; i < 38; i++ {
			mgr.ingestPCMFrame(quiet)
			time.Sleep(2 * time.Millisecond)
		}
	}()

	res, err := mgr.executeDeepSeekTurn(context.Background(), cfg, "讲个故事")
	if err != nil {
		t.Fatalf("executeDeepSeekTurn error: %v", err)
	}
	if res.InterruptedText != "换个话题聊聊" {
		t.Fatalf("expected barge-in text '换个话题聊聊', got %+v", res)
	}
	playerMu.Lock()
	p := player
	playerMu.Unlock()
	if p == nil || !p.aborted.Load() {
		t.Fatal("expected player to be aborted on semantic barge-in")
	}
	// Ducks should show true (backchannel), false (restored), true (real barge-in).
	if len(p.ducks) < 3 || !p.ducks[0] || p.ducks[1] || !p.ducks[2] {
		t.Fatalf("expected duck->unduck->duck sequence, got %v", p.ducks)
	}
}

func TestLingxinFullDuplexSessionMock(t *testing.T) {
	mgr, _ := setupTestAssistantEnv(t)
	var player *fakeAudioPlayer
	newAudioPlayerFunc = func(format string) audioOutput {
		player = &fakeAudioPlayer{}
		return player
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("app_id") != "app1" || r.Header.Get("signature") == "" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer ws.Close(websocket.StatusNormalClosure, "")
		_, data, err := ws.Read(r.Context())
		if err != nil {
			return
		}
		var start struct {
			Header struct {
				Action string `json:"action"`
				TaskID string `json:"task_id"`
			} `json:"header"`
		}
		_ = json.Unmarshal(data, &start)
		if start.Header.Action != "start_task" {
			return
		}
		sendText := func(v any) {
			b, _ := json.Marshal(v)
			_ = ws.Write(r.Context(), websocket.MessageText, b)
		}
		sendText(map[string]any{
			"header":  map[string]any{"action": "task_started", "task_id": start.Header.TaskID, "code": "20000001"},
			"payload": map[string]any{},
		})
		sendText(map[string]any{
			"header":  map[string]any{"action": "asr_ended", "task_id": start.Header.TaskID},
			"payload": map[string]any{"text": "北京天气", "chat_round_id": "CR_1"},
		})
		sendText(map[string]any{
			"header":  map[string]any{"action": "text_output", "task_id": start.Header.TaskID, "code": "20000001"},
			"payload": map[string]any{"type": "agent_response_text", "result": "北京今天晴。"},
		})
		_ = ws.Write(r.Context(), websocket.MessageBinary, []byte("ID3\x03\x00testmp3audio"))
		sendText(map[string]any{
			"header":  map[string]any{"action": "task_interrupted", "task_id": start.Header.TaskID},
			"payload": map[string]any{},
		})
		sendText(map[string]any{
			"header":  map[string]any{"action": "task_ended", "task_id": start.Header.TaskID, "code": "20000001"},
			"payload": map[string]any{"type": "timeout"},
		})
	}))
	defer srv.Close()

	cfg := defaultAIAssistantConfig()
	cfg.Provider = assistantProviderLingxin
	cfg.Lingxin.AppID = "app1"
	cfg.Lingxin.AppKey = "key1"
	cfg.Lingxin.SN = "SN1"
	cfg.Lingxin.AIAppCode = "app_t_demo"
	cfg.Lingxin.WSURL = "ws" + strings.TrimPrefix(srv.URL, "http")

	if err := mgr.runLingxinVoiceSession(context.Background(), cfg); err != nil {
		t.Fatalf("runLingxinVoiceSession error: %v", err)
	}
	if player == nil || !player.aborted.Load() {
		t.Fatal("expected player abort on task_interrupted")
	}
	if len(mgr.history) != 2 || mgr.history[0].Text != "北京天气" || !mgr.history[1].Interrupted {
		t.Fatalf("unexpected Lingxin history: %+v", mgr.history)
	}
}

func withLocalAddr(req *http.Request) *http.Request {
	ctx := context.WithValue(req.Context(), http.LocalAddrContextKey, &net.TCPAddr{IP: net.ParseIP("127.0.0.1"), Port: 80})
	return req.WithContext(ctx)
}

func TestAssistantRoutesAndAssets(t *testing.T) {
	mgr, _ := setupTestAssistantEnv(t)
	mgr.appendHistory(aiChatMessage{Role: "user", Provider: assistantProviderBailian, Text: "hi"})

	req := withLocalAddr(httptest.NewRequest(http.MethodGet, "http://127.0.0.1/api/assistant", nil))
	rec := httptest.NewRecorder()
	serve(rec, req)
	if rec.Code != 200 {
		t.Fatalf("GET /api/assistant status = %d: %s", rec.Code, rec.Body.String())
	}

	reqJS := withLocalAddr(httptest.NewRequest(http.MethodGet, "http://127.0.0.1/assistant.js", nil))
	recJS := httptest.NewRecorder()
	serve(recJS, reqJS)
	if recJS.Code != 200 || !strings.Contains(recJS.Body.String(), "initVoiceAssistantPage") {
		t.Fatalf("GET /assistant.js failed: %d", recJS.Code)
	}

	reqClear := withLocalAddr(httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/assistant-action", strings.NewReader(`{"action":"clear-history"}`)))
	reqClear.Header.Set("Content-Type", "application/json")
	reqClear.Header.Set("X-CMCC-Request", "1")
	recClear := httptest.NewRecorder()
	serve(recClear, reqClear)
	if recClear.Code != 200 || len(mgr.history) != 0 {
		t.Fatalf("clear-history failed: status=%d hist=%d", recClear.Code, len(mgr.history))
	}
}
