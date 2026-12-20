// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func TestVoiceprintGranularPermissionsAndSpeakerContext(t *testing.T) {
	m := newVoiceprintManager()
	ownerVec := normalizeVec32([]float32{1, 0, 0, 0})
	childVec := normalizeVec32([]float32{0, 1, 0, 0})
	guestVec := normalizeVec32([]float32{0, 0, 1, 0})

	m.cfg = voiceprintConfig{
		Enabled:              true,
		AllowUnknown:         false,
		InjectSpeakerContext: true,
		Sensitivity:          "standard",
		RejectAction:         "flash",
		BypassButton:         true,
		Members: []voiceprintMember{
			{ID: "m1", Name: "爸爸", Note: "管理员，喜欢简短回复", AllowChat: true, Samples: [][]float32{ownerVec}, Mean: ownerVec},
			{ID: "m2", Name: "小朋友", Note: "儿童模式", AllowChat: false, Samples: [][]float32{childVec}, Mean: childVec},
		},
	}

	// 1. Authorized registered member -> allowed + system prompt & label populated.
	vOwner := m.evaluateEmbedding(ownerVec, 2, 120, "test", true)
	if !vOwner.Allowed || !vOwner.Matched || vOwner.MemberName != "爸爸" {
		t.Fatalf("expected owner allowed, got %+v", vOwner)
	}
	sp := m.FormatSystemPrompt("你是智能音箱", vOwner)
	if !strings.Contains(sp, "爸爸") || !strings.Contains(sp, "管理员") {
		t.Fatalf("expected speaker context in system prompt, got %q", sp)
	}
	if label := m.SpeakerLabelForMessage(vOwner); label != "爸爸" {
		t.Fatalf("expected speaker label 爸爸, got %q", label)
	}

	// 2. Registered member with allowChat=false -> denied!
	vChild := m.evaluateEmbedding(childVec, 2, 115, "test", true)
	if vChild.Allowed || !vChild.Matched || vChild.MemberName != "小朋友" {
		t.Fatalf("expected muted member denied, got %+v", vChild)
	}

	// 3. Unknown visitor when allowUnknown=false -> denied!
	vGuest := m.evaluateEmbedding(guestVec, 2, 110, "test", true)
	if vGuest.Allowed || vGuest.Matched {
		t.Fatalf("expected unknown speaker denied when allowUnknown=false, got %+v", vGuest)
	}

	// 4. Unknown visitor when allowUnknown=true -> allowed + identified as 未注册访客!
	m.cfg.AllowUnknown = true
	vGuestAllowed := m.evaluateEmbedding(guestVec, 2, 110, "test", true)
	if !vGuestAllowed.Allowed || vGuestAllowed.Matched {
		t.Fatalf("expected unknown speaker allowed when allowUnknown=true, got %+v", vGuestAllowed)
	}
	if label := m.SpeakerLabelForMessage(vGuestAllowed); label != "未注册访客" {
		t.Fatalf("expected 未注册访客 label, got %q", label)
	}
	spGuest := m.FormatSystemPrompt("你是智能音箱", vGuestAllowed)
	if !strings.Contains(spGuest, "未注册访客") {
		t.Fatalf("expected visitor note in system prompt, got %q", spGuest)
	}

	// 5. Grey-zone Stage-1 wake -> allowed tentatively with GreyZone=true.
	greyVec := normalizeVec32([]float32{0.55, 0, 0.835, 0}) // cosine with ownerVec = 0.55 (between 0.48 and 0.62)
	vGrey1 := m.evaluateEmbedding(greyVec, 1, 100, "wake", false)
	if !vGrey1.GreyZone || !vGrey1.Allowed {
		t.Fatalf("expected Stage-1 grey zone tentatively allowed, got %+v", vGrey1)
	}
}

func TestAdaptiveVADThresholds(t *testing.T) {
	// Quiet room (-71.8 dBFS measured on CMCC-S1 pcm.sock): must trigger easily on -47 dBFS speech.
	start, stop := adaptiveVADThresholds(-71.8)
	if start != -54.0 || stop != -57.0 {
		t.Fatalf("quiet room thresholds = (%.1f, %.1f), want (-54.0, -57.0)", start, stop)
	}
	if -47.5 < start {
		t.Fatalf("expected -47.5 dBFS far-field speech to trigger start threshold %.1f", start)
	}

	// Moderate room (-58 dBFS): 12 dB above noise floor -> -46 dBFS.
	start, stop = adaptiveVADThresholds(-58.0)
	if start != -46.0 || stop != -49.0 {
		t.Fatalf("moderate room thresholds = (%.1f, %.1f), want (-46.0, -49.0)", start, stop)
	}

	// Noisy room (-40 dBFS): clamped at -34 dBFS.
	start, stop = adaptiveVADThresholds(-40.0)
	if start != -34.0 || stop != -37.0 {
		t.Fatalf("noisy room thresholds = (%.1f, %.1f), want (-34.0, -37.0)", start, stop)
	}
}

func TestHAHouseholdVoiceprintGateSignal(t *testing.T) {
	origModel := model
	origVP := voicePrint
	defer func() {
		model = origModel
		voicePrint = origVP
	}()

	model = "CMCC-S1"
	vp := newVoiceprintManager()
	ownerVec := normalizeVec32([]float32{1, 0, 0, 0})
	vp.cfg = voiceprintConfig{
		Enabled:      true,
		AllowUnknown: false,
		Sensitivity:  "standard",
		Members: []voiceprintMember{
			{ID: "m1", Name: "主人", AllowChat: true, Samples: [][]float32{ownerVec}, Mean: ownerVec},
		},
	}
	voicePrint = vp

	var sent []string
	h := household{
		online: true,
		send:   func(s string) { sent = append(sent, s) },
	}
	if !h.shouldEnableRecognition() {
		t.Fatal("expected household recognition enabled when CMCC-S1 voiceprint policy is active")
	}
	h.publishEnabled()
	if len(sent) != 1 || sent[0] != "profiles 1" {
		t.Fatalf("expected 'profiles 1', got %v", sent)
	}

	// Stage-2 HA check must reject a weak grey-zone score (0.50 < midpoint 0.55).
	weakGrey := normalizeVec32([]float32{0.50, 0, 0.866, 0})
	v := vp.evaluateEmbedding(weakGrey, 2, 120, "ha-wake", false)
	if v.Allowed {
		t.Fatalf("expected Stage-2 HA gate to reject weak grey-zone score 0.50, got %+v", v)
	}
}

func TestAssistantAdaptiveVADAndDeepSeekVoiceRouting(t *testing.T) {
	// Room floor -68.0 dBFS, medium sensitivity -> start -56.0 dBFS:
	// triggers reliably even on soft -53 dBFS speech.
	start, stop := assistantVADThresholds(-68.0, "medium")
	if start != -56.0 || stop != -59.0 {
		t.Fatalf("unexpected medium thresholds for -68.0 floor: start=%.2f stop=%.2f", start, stop)
	}
	if -53.0 < start {
		t.Fatalf("expected soft -53 dBFS speech to trigger start %.2f", start)
	}

	cfg := defaultAIAssistantConfig()
	if deepseekUsesBailianVoice(cfg) {
		t.Fatal("expected default DeepSeek voice routing without Bailian key")
	}
	cfg.Bailian.APIKey = "sk-bailian-test"
	if !deepseekUsesBailianVoice(cfg) {
		t.Fatal("expected Bailian ASR/TTS enabled automatically when Bailian API key is filled")
	}
}

func TestCleanSpokenMemberName(t *testing.T) {
	cases := map[string]string{
		"我叫小明。":      "小明",
		"你好，请叫我爸爸吧！": "爸爸",
		"我是妈妈呀":      "妈妈",
		"称呼我一颗赛艇":    "一颗赛艇",
		"嗯":          "",
		"   ":        "",
	}
	for in, want := range cases {
		if got := cleanSpokenMemberName(in); got != want {
			t.Errorf("cleanSpokenMemberName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestStreamOpenAIChatWithToolsLoop(t *testing.T) {
	origExec := assistantToolExecutor
	defer func() { assistantToolExecutor = origExec }()

	var calledName, calledArgs string
	assistantToolExecutor = func(name, args string) string {
		calledName = name
		calledArgs = args
		return `{"ok":true,"percent":35}`
	}

	round := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		round++
		var req map[string]any
		_ = json.NewDecoder(r.Body).Decode(&req)
		w.Header().Set("Content-Type", "text/event-stream")
		if round == 1 {
			if _, ok := req["tools"]; !ok {
				t.Errorf("expected tools field on round 1")
			}
			_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"call_1\",\"type\":\"function\",\"function\":{\"name\":\"control_volume\",\"arguments\":\"{\\\"action\\\":\\\"set\\\"\"}}]}}]}\n\n")
			_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"function\":{\"arguments\":\",\\\"percent\\\":35}\"}}]}}]}\n\n")
			_, _ = io.WriteString(w, "data: [DONE]\n\n")
			return
		}
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"好的，音量已调到百分之三十五。\"}}]}\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()

	var streamed strings.Builder
	got, err := streamOpenAIChatWithTools(context.Background(), srv.Client(), srv.URL, "sk-test", "deepseek-flash", []chatMsg{
		{Role: "user", Content: "把音量调到35"},
	}, func(d string) error {
		streamed.WriteString(d)
		return nil
	})
	if err != nil {
		t.Fatalf("streamOpenAIChatWithTools error: %v", err)
	}
	if calledName != "control_volume" || !strings.Contains(calledArgs, "35") {
		t.Fatalf("unexpected tool call: %s(%s)", calledName, calledArgs)
	}
	if !strings.Contains(got, "三十五") || streamed.String() != got {
		t.Fatalf("unexpected streamed reply: got=%q streamed=%q", got, streamed.String())
	}
}

func TestEndConversationSilentToolCall(t *testing.T) {
	rounds := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rounds++
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"call_stop\",\"type\":\"function\",\"function\":{\"name\":\"end_conversation\",\"arguments\":\"{\\\"reason\\\":\\\"用户要求退下\\\"}\"}}]}}]}\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()

	var spoken strings.Builder
	got, err := streamOpenAIChatWithTools(context.Background(), srv.Client(), srv.URL, "sk-test", "deepseek-flash", []chatMsg{
		{Role: "user", Content: "退下吧"},
	}, func(d string) error {
		spoken.WriteString(d)
		return nil
	})
	if err != errAssistantSilentStop {
		t.Fatalf("expected errAssistantSilentStop, got err=%v text=%q", err, got)
	}
	if rounds != 1 || spoken.Len() != 0 {
		t.Fatalf("expected immediate silent stop on round 1 with zero spoken text, got rounds=%d spoken=%q", rounds, spoken.String())
	}
	for _, phrase := range []string{"闭嘴", "退下", "你走吧", "没事了"} {
		if got := evaluateSemanticBargeIn(phrase, ""); got != bargeInStop {
			t.Errorf("evaluateSemanticBargeIn(%q) = %v, want bargeInStop", phrase, got)
		}
	}
}

func TestControlConversationModeTool(t *testing.T) {
	mgr, _ := setupTestAssistantEnv(t)
	if !mgr.configCopy().ContinuousEnabled || mgr.configCopy().ContinuousTimeoutSec != 15 {
		t.Fatalf("unexpected default continuous config: %+v", mgr.configCopy())
	}

	// Switch to single-turn mode + update timeout to 30s.
	res1 := executeAssistantToolCallDefault("control_conversation_mode", `{"mode":"single","timeout_sec":30}`)
	if !strings.Contains(res1, `"ok":true`) || !strings.Contains(res1, `"mode":"single"`) || !strings.Contains(res1, `"timeoutSec":30`) {
		t.Fatalf("unexpected single mode tool result: %s", res1)
	}
	if cfg := mgr.configCopy(); cfg.ContinuousEnabled || cfg.ContinuousTimeoutSec != 30 {
		t.Fatalf("expected single mode & 30s timeout, got %+v", cfg)
	}

	// Switch back to continuous mode with 25s timeout.
	res2 := executeAssistantToolCallDefault("control_conversation_mode", `{"mode":"continuous","timeout_sec":25}`)
	if !strings.Contains(res2, `"ok":true`) || !strings.Contains(res2, `"mode":"continuous"`) || !strings.Contains(res2, `"timeoutSec":25`) {
		t.Fatalf("unexpected continuous mode tool result: %s", res2)
	}
	if cfg := mgr.configCopy(); !cfg.ContinuousEnabled || cfg.ContinuousTimeoutSec != 25 {
		t.Fatalf("expected continuous mode & 25s timeout, got %+v", cfg)
	}
}

func TestCustomSeparatedProviderStreamingTTSAndASR(t *testing.T) {
	mgr, _ := setupTestAssistantEnv(t)

	var asrAuth, llmAuth, ttsAuth string
	var ttsSentences []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/asr/v1/audio/transcriptions":
			asrAuth = r.Header.Get("Authorization")
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"text":"你好世界"}`)
		case "/llm/v1/chat/completions":
			llmAuth = r.Header.Get("Authorization")
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"第一句你好！\"}}]}\n\n")
			_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"第二句再见。\"}}]}\n\n")
			_, _ = io.WriteString(w, "data: [DONE]\n\n")
		case "/tts/v1/audio/speech":
			ttsAuth = r.Header.Get("Authorization")
			var req map[string]any
			_ = json.NewDecoder(r.Body).Decode(&req)
			ttsSentences = append(ttsSentences, req["input"].(string))
			flusher, _ := w.(http.Flusher)
			// Stream two separate chunks to verify chunked streaming.
			_, _ = w.Write([]byte{1, 2, 3, 4})
			if flusher != nil {
				flusher.Flush()
			}
			_, _ = w.Write([]byte{5, 6, 7, 8})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	var player *fakeAudioPlayer
	newAudioPlayerFunc = func(format string) audioOutput {
		if format != "pcm:24000" {
			t.Errorf("expected pcm:24000 format, got %q", format)
		}
		player = &fakeAudioPlayer{}
		return player
	}

	cfg := defaultAIAssistantConfig()
	cfg.Provider = assistantProviderCustom
	cfg.Custom = customAssistantConfig{
		ASRBaseURL:    srv.URL + "/asr/v1",
		ASRAPIKey:     "sk-asr-key",
		ASRModel:      "whisper-1",
		ASRLanguage:   "zh",
		LLMBaseURL:    srv.URL + "/llm/v1",
		LLMAPIKey:     "sk-llm-key",
		LLMModel:      "custom-llm",
		TTSBaseURL:    srv.URL + "/tts/v1",
		TTSAPIKey:     "sk-tts-key",
		TTSModel:      "tts-1",
		TTSVoice:      "nova",
		TTSFormat:     "pcm",
		TTSSampleRate: 24000,
		TTSSpeed:      1.0,
	}

	heard, err := customTranscribeWAV(context.Background(), cfg.Custom, encodePCM16WAV([]byte{1, 2, 3, 4}, 16000))
	if err != nil || heard != "你好世界" || asrAuth != "Bearer sk-asr-key" {
		t.Fatalf("customTranscribeWAV = (%q, %v) auth=%q", heard, err, asrAuth)
	}

	if _, err := mgr.executeCustomTurn(context.Background(), cfg, heard); err != nil {
		t.Fatalf("executeCustomTurn error: %v", err)
	}
	if llmAuth != "Bearer sk-llm-key" || ttsAuth != "Bearer sk-tts-key" {
		t.Fatalf("expected separate auth headers, got llm=%q tts=%q", llmAuth, ttsAuth)
	}
	if len(ttsSentences) < 2 {
		t.Fatalf("expected sentence-pipelined streaming TTS calls, got %v", ttsSentences)
	}
	if player == nil || player.totalBytes() != len(ttsSentences)*8 {
		t.Fatalf("expected all streamed PCM chunks written, got player=%v bytes=%d", player != nil, player.totalBytes())
	}

	// Verify WAV header stripping helper.
	wav := encodePCM16WAV([]byte{10, 20, 30, 40}, 16000)
	trimmed, ok := stripWAVHeader(wav)
	if !ok || len(trimmed) != 4 || trimmed[0] != 10 || trimmed[3] != 40 {
		t.Fatalf("stripWAVHeader failed: ok=%v trimmed=%v", ok, trimmed)
	}
}

func makeSinePCMFrame(dbfs float64) []byte {
	amp := math.Pow(10.0, dbfs/20.0) * 32767.0 * math.Sqrt2
	if amp > 32767.0 {
		amp = 32767.0
	}
	buf := make([]byte, pcmFrameBytes)
	n := pcmFrameBytes / 2
	for i := 0; i < n; i++ {
		s := int16(amp * math.Sin(2*math.Pi*440.0*float64(i)/16000.0))
		binary.LittleEndian.PutUint16(buf[i*2:i*2+2], uint16(s))
	}
	return buf
}

func isAllZeroPCM(b []byte) bool {
	for _, v := range b {
		if v != 0 {
			return false
		}
	}
	return true
}

func TestLingxinUplinkEchoGate(t *testing.T) {
	gate := newLingxinUplinkGate()
	t0 := time.UnixMilli(1_700_000_000_000)

	softFrame := makeSinePCMFrame(-53.0)
	echoFrame := makeSinePCMFrame(-34.0)
	bargeFrame := makeSinePCMFrame(-20.0)

	// 1. Outside echo window: soft speech passes through unchanged.
	out, duck := gate.ProcessFrame(t0, softFrame, true, "medium", -68.0, true)
	if len(out) != 1 || isAllZeroPCM(out[0]) || duck != 0 {
		t.Fatalf("expected soft speech passthrough outside echo window, got len=%d zero=%v duck=%d", len(out), isAllZeroPCM(out[0]), duck)
	}

	// 2. During playback with bargeInEnabled=false: even loud audio is gated to silence,
	// and remains gated for the drain + 320ms room tail window.
	drainAt := t0.Add(600 * time.Millisecond)
	gate.MarkPlaybackAudio(t0, drainAt.UnixMilli())
	out, duck = gate.ProcessFrame(t0.Add(100*time.Millisecond), bargeFrame, false, "medium", -68.0, true)
	if len(out) != 1 || len(out[0]) != pcmFrameBytes || !isAllZeroPCM(out[0]) || duck != 0 {
		t.Fatalf("expected silence during playback when barge-in disabled, got len=%d bytes=%d zero=%v duck=%d", len(out), len(out[0]), isAllZeroPCM(out[0]), duck)
	}

	// Regression: even WITHOUT MarkPlaybackFinished (multi-round Lingxin omits task_ended
	// between rounds), IsEchoWindow MUST automatically expire after drainUntil + 320ms!
	out, _ = gate.ProcessFrame(drainAt.Add(200*time.Millisecond), softFrame, false, "medium", -68.0, true)
	if !isAllZeroPCM(out[0]) {
		t.Fatalf("expected silence during 320ms drain tail hold")
	}
	out, _ = gate.ProcessFrame(drainAt.Add(350*time.Millisecond), softFrame, false, "medium", -68.0, true)
	if isAllZeroPCM(out[0]) {
		t.Fatalf("expected Round-2 soft speech passthrough after drain+320ms without task_ended")
	}

	// Explicit finish tail check.
	finTime := drainAt.Add(1 * time.Second)
	gate.MarkPlaybackFinished(finTime)
	out, _ = gate.ProcessFrame(finTime.Add(200*time.Millisecond), bargeFrame, false, "medium", -68.0, true)
	if !isAllZeroPCM(out[0]) {
		t.Fatalf("expected silence during 320ms finish tail hold")
	}
	out, _ = gate.ProcessFrame(finTime.Add(350*time.Millisecond), softFrame, false, "medium", -68.0, true)
	if isAllZeroPCM(out[0]) {
		t.Fatalf("expected passthrough resumed after 320ms finish tail hold")
	}

	// 3. During playback with bargeInEnabled=true (medium, speech.sock):
	// residual speaker echo (-34 dBFS) stays muted; sustained near-field speech (-20 dBFS) breaks through and ducks.
	tPlay := finTime.Add(1 * time.Second)
	gate.MarkPlaybackAudio(tPlay, tPlay.Add(1*time.Second).UnixMilli())
	for i := 0; i < 20; i++ {
		out, duck = gate.ProcessFrame(tPlay.Add(time.Duration(i*16)*time.Millisecond), echoFrame, true, "medium", -68.0, true)
		if len(out) != 1 || !isAllZeroPCM(out[0]) || duck != 0 {
			t.Fatalf("frame %d: expected -34 dBFS echo to stay suppressed, got len=%d zero=%v duck=%d", i, len(out), isAllZeroPCM(out[0]), duck)
		}
	}

	opened := false
	for i := 0; i < 10; i++ {
		out, duck = gate.ProcessFrame(tPlay.Add(time.Duration((20+i)*16)*time.Millisecond), bargeFrame, true, "medium", -68.0, true)
		if i < 9 {
			if len(out) != 1 || !isAllZeroPCM(out[0]) || duck != 0 {
				t.Fatalf("frame %d: expected gate still closed before 10 loud frames on speech.sock", i)
			}
		} else {
			if len(out) < 9 || duck != 1 || isAllZeroPCM(out[len(out)-1]) {
				t.Fatalf("frame %d: expected barge-in gate open with preRoll + duck, got len=%d duck=%d", i, len(out), duck)
			}
			opened = true
		}
	}
	if !opened {
		t.Fatal("expected barge-in gate to open")
	}

	// Even immediately after MarkPlaybackAborted, ongoing user speech must keep passing through.
	tAbort := tPlay.Add(600 * time.Millisecond)
	gate.MarkPlaybackAborted(tAbort)
	out, _ = gate.ProcessFrame(tAbort.Add(50*time.Millisecond), bargeFrame, true, "medium", -68.0, true)
	if len(out) != 1 || isAllZeroPCM(out[0]) {
		t.Fatalf("expected active barge-in speech to keep passing after MarkPlaybackAborted")
	}
}

func TestBailianBargeInDoubleTalkGate(t *testing.T) {
	gate := newBailianBargeGate()
	residualEcho := makeSinePCMFrame(-42.0)
	nearSpeech := makeSinePCMFrame(-25.0)
	quiet := makeSinePCMFrame(-65.0)

	// Residual post-AEC echo (-42 dBFS) must stay gated to silence frames.
	for i := 0; i < 20; i++ {
		out, duck := gate.ProcessFrame(residualEcho, "medium", -68.0, true)
		if len(out) != 1 || len(out[0]) != pcmFrameBytes || !isAllZeroPCM(out[0]) || duck != 0 {
			t.Fatalf("frame %d: expected -42 dBFS residual echo gated to silence, got len=%d zero=%v duck=%d", i, len(out), isAllZeroPCM(out[0]), duck)
		}
	}

	// Sustained near-field speech (-25 dBFS, 6 frames = 96 ms) opens gate, flushes preRoll, and ducks.
	var opened bool
	for i := 0; i < 6; i++ {
		out, duck := gate.ProcessFrame(nearSpeech, "medium", -68.0, true)
		if i < 5 {
			if len(out) != 1 || !isAllZeroPCM(out[0]) || duck != 0 {
				t.Fatalf("frame %d: expected gate still closed before 6 loud frames", i)
			}
		} else {
			if len(out) < 6 || duck != 1 || isAllZeroPCM(out[len(out)-1]) {
				t.Fatalf("frame %d: expected gate open with preRoll + duck, got len=%d duck=%d", i, len(out), duck)
			}
			opened = true
		}
	}
	if !opened {
		t.Fatal("expected bailian barge-in gate to open")
	}

	// 25 quiet frames (~400 ms) must close the gate and unduck playback.
	unducked := false
	for i := 0; i < 25; i++ {
		out, duck := gate.ProcessFrame(quiet, "medium", -68.0, true)
		if i < 24 {
			if duck != 0 {
				t.Fatalf("frame %d: expected still open before 25 quiet frames", i)
			}
		} else if duck == -1 && isAllZeroPCM(out[0]) {
			unducked = true
		}
	}
	if !unducked {
		t.Fatal("expected gate to close and emit duck=-1 after 25 quiet frames")
	}
}

func TestBailianTTSProtocolFrames(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			t.Errorf("ws accept: %v", err)
			return
		}
		defer ws.Close(websocket.StatusNormalClosure, "done")

		ctx := r.Context()
		var gotTaskID string
		for {
			_, raw, err := ws.Read(ctx)
			if err != nil {
				return
			}
			var frame struct {
				Header struct {
					Action    string `json:"action"`
					TaskID    string `json:"task_id"`
					Streaming string `json:"streaming"`
				} `json:"header"`
				Payload struct {
					Parameters map[string]any `json:"parameters"`
					Input      map[string]any `json:"input"`
				} `json:"payload"`
			}
			if err := json.Unmarshal(raw, &frame); err != nil {
				t.Errorf("unmarshal ws frame: %v", err)
				return
			}
			if frame.Header.Streaming != "duplex" {
				t.Errorf("action %s missing header.streaming=duplex: %s", frame.Header.Action, string(raw))
			}
			if frame.Payload.Input == nil {
				t.Errorf("action %s missing payload.input: %s", frame.Header.Action, string(raw))
			}
			switch frame.Header.Action {
			case "run-task":
				gotTaskID = frame.Header.TaskID
				if _, ok := frame.Payload.Parameters["rate"]; !ok {
					t.Errorf("run-task missing rate parameter: %s", string(raw))
				}
				if _, bad := frame.Payload.Parameters["speech_rate"]; bad {
					t.Errorf("run-task should not send legacy speech_rate: %s", string(raw))
				}
				_ = ws.Write(ctx, websocket.MessageText, []byte(`{"header":{"task_id":"`+gotTaskID+`","event":"task-started"},"payload":{}}`))
			case "continue-task":
				if frame.Header.TaskID != gotTaskID {
					t.Errorf("continue-task mismatched task_id")
				}
				_ = ws.Write(ctx, websocket.MessageBinary, []byte{1, 2, 3, 4, 5, 6})
			case "finish-task":
				if frame.Header.TaskID != gotTaskID {
					t.Errorf("finish-task mismatched task_id")
				}
				_ = ws.Write(ctx, websocket.MessageText, []byte(`{"header":{"task_id":"`+gotTaskID+`","event":"task-finished"},"payload":{}}`))
				return
			}
		}
	}))
	defer srv.Close()

	cfg := defaultAIAssistantConfig()
	cfg.Bailian.APIKey = "sk-test"
	cfg.Bailian.WSURL = "ws" + strings.TrimPrefix(srv.URL, "http")

	player := &fakeAudioPlayer{}
	tts, err := dialBailianTTS(context.Background(), cfg, player)
	if err != nil {
		t.Fatalf("dialBailianTTS error: %v", err)
	}
	defer tts.Close()

	if err := tts.SendText(context.Background(), "测试合成"); err != nil {
		t.Fatalf("SendText error: %v", err)
	}
	if err := tts.Finish(context.Background()); err != nil {
		t.Fatalf("Finish error: %v", err)
	}
	if player.totalBytes() != 6 {
		t.Fatalf("expected 6 PCM bytes played, got %d", player.totalBytes())
	}
}
