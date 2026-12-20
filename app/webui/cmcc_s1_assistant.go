// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
)

const (
	assistantProviderHA       = "ha"
	assistantProviderBailian  = "bailian"
	assistantProviderDeepSeek = "deepseek"
	assistantProviderLingxin  = "lingxin"
	assistantProviderCustom   = "custom"

	assistantConfigFileName  = "ai-assistant.json"
	assistantHistoryFileName = "ai-assistant-history.json"
	lingxinSeqFileName       = "lingxin-seq.json"

	pcmFrameSamples = 256
	pcmFrameBytes   = pcmFrameSamples * 2
	maxStoredTurns  = 100
)

var (
	assistantFlagFile       = "/run/cmcc-ai-assistant.active"
	pcmTapSockPath          = "/run/cmcc-sherpa-wake/pcm.sock"
	assistantSpeechSockPath = "/run/cmcc-ha-data/speech.sock"
	assistantPlayDev        = "cmcc_speaker"

	newAudioPlayerFunc = func(format string) audioOutput {
		return newSpeakerAudioPlayer(format, assistantPlayDev)
	}
	assistantHTTPClient = &http.Client{Timeout: 0}
)

type bailianConfig struct {
	APIKey      string `json:"apiKey,omitempty"`
	WorkspaceID string `json:"workspaceId"`
	BaseURL     string `json:"baseUrl"`
	WSURL       string `json:"wsUrl"`
	Model       string `json:"model"`
	ASRModel    string `json:"asrModel"`
	TTSModel    string `json:"ttsModel"`
	TTSVoice    string `json:"ttsVoice"`
}

type deepseekConfig struct {
	APIKey        string `json:"apiKey,omitempty"`
	BaseURL       string `json:"baseUrl"`
	Model         string `json:"model"`
	TTSVoice      string `json:"ttsVoice"`
	UseBailianASR bool   `json:"useBailianAsr"`
	FastJudge     bool   `json:"fastJudge"`
}

type lingxinConfig struct {
	AppID         string `json:"appId"`
	AppKey        string `json:"appKey,omitempty"`
	SN            string `json:"sn"`
	AIAppCode     string `json:"aiAppCode"`
	WSURL         string `json:"wsUrl"`
	AudioFormat   string `json:"audioFormat"`
	FlowControlKB int    `json:"flowControlKb"`
}

type aiAssistantConfig struct {
	Provider             string         `json:"provider"`
	SystemPrompt         string         `json:"systemPrompt"`
	ContinuousEnabled    bool           `json:"continuousEnabled"`
	ContinuousTimeoutSec int            `json:"continuousTimeoutSec"`
	MaxHistoryTurns      int            `json:"maxHistoryTurns"`
	BargeInEnabled       bool           `json:"bargeInEnabled"`
	BargeInSensitivity   string         `json:"bargeInSensitivity"`
	BackchannelWords     string         `json:"backchannelWords"`
	Bailian              bailianConfig         `json:"bailian"`
	DeepSeek             deepseekConfig        `json:"deepseek"`
	Lingxin              lingxinConfig         `json:"lingxin"`
	Custom               customAssistantConfig `json:"custom"`
}

type aiChatMessage struct {
	ID           string  `json:"id"`
	Role         string  `json:"role"`
	Provider     string  `json:"provider"`
	Model        string  `json:"model,omitempty"`
	Text         string  `json:"text"`
	SpeakerName  string  `json:"speakerName,omitempty"`
	SpeakerScore float64 `json:"speakerScore,omitempty"`
	Interrupted  bool    `json:"interrupted,omitempty"`
	Timestamp    int64   `json:"timestamp"`
	LatencyMs    int64   `json:"latencyMs,omitempty"`
}

type aiAssistantStatus struct {
	Enabled             bool    `json:"enabled"`
	Provider            string  `json:"provider"`
	Phase               string  `json:"phase"`
	Connected           bool    `json:"connected"`
	ActiveSessionID     string  `json:"activeSessionId,omitempty"`
	CurrentTurn         int     `json:"currentTurn"`
	BargeInCount        int     `json:"bargeInCount"`
	LastWakeWord        string  `json:"lastWakeWord,omitempty"`
	LastWakeAt          int64   `json:"lastWakeAt,omitempty"`
	CurrentSpeaker      string  `json:"currentSpeaker,omitempty"`
	CurrentSpeakerScore float64 `json:"currentSpeakerScore,omitempty"`
	LiveUserText        string  `json:"liveUserText,omitempty"`
	LiveAssistantText   string  `json:"liveAssistantText,omitempty"`
	LastError           string  `json:"lastError,omitempty"`
	LastErrorAt         int64   `json:"lastErrorAt,omitempty"`
	PCMConnected        bool    `json:"pcmConnected"`
	VADSpeaking         bool    `json:"vadSpeaking"`
	VADDbfs             float64 `json:"vadDbfs"`
	LingxinSessionSeq   int64   `json:"lingxinSessionSeq,omitempty"`
	LingxinRoundSeq     int64   `json:"lingxinRoundSeq,omitempty"`
}

type chatMsg struct {
	Role       string         `json:"role"`
	Content    string         `json:"content"`
	ToolCallID string         `json:"tool_call_id,omitempty"`
	ToolCalls  []chatToolCall `json:"tool_calls,omitempty"`
}

type audioOutput interface {
	Write(chunk []byte) error
	SetDuck(duck bool)
	DrainUntilUnixMilli() int64
	Finish(ctx context.Context) error
	Abort()
}

type assistantManager struct {
	mu          sync.Mutex
	cfg         aiAssistantConfig
	history     []aiChatMessage
	status      aiAssistantStatus
	lingxinSess int64
	lingxinRnd  int64
	sessionBeam int

	tapMu           sync.Mutex
	tapConnected    bool
	usingSpeechSock bool
	vadSpeaking     bool
	vadDbfs         float64
	vadNoiseFloor   float64
	speechFrames    int
	preRoll         [][]byte
	tapSub          chan []byte

	playbackUntilMs atomic.Int64

	runMu            sync.Mutex
	sessionCtx       context.Context
	sessionStop      context.CancelFunc
	sessionDone      chan struct{}
	sessionSpeaker   voiceprintVerdict
	sessionBypassSV  bool

	lingxinConnMu sync.Mutex
	started       atomic.Bool
	wakeSeqInit   bool
	lastWakeSeq   uint64
}

var aiAssistant = newAssistantManager()

func newAssistantManager() *assistantManager {
	m := &assistantManager{
		cfg:           defaultAIAssistantConfig(),
		vadNoiseFloor: -68.0,
		sessionBeam:   -1,
		status: aiAssistantStatus{
			Provider: assistantProviderHA,
			Phase:    "idle",
		},
	}
	return m
}

func (m *assistantManager) extendPlaybackUntil(untilMs int64) {
	for {
		cur := m.playbackUntilMs.Load()
		if cur >= untilMs {
			return
		}
		if m.playbackUntilMs.CompareAndSwap(cur, untilMs) {
			return
		}
	}
}

func (m *assistantManager) markPlaybackTail(tail time.Duration) {
	m.playbackUntilMs.Store(time.Now().Add(tail).UnixMilli())
	m.flushPreRoll()
}

func (m *assistantManager) isPlaybackWindow(now time.Time) bool {
	return now.UnixMilli() < m.playbackUntilMs.Load()
}

func (m *assistantManager) waitPlaybackTail(ctx context.Context) {
	for {
		remMs := m.playbackUntilMs.Load() - time.Now().UnixMilli()
		if remMs <= 0 {
			return
		}
		if remMs > 400 {
			remMs = 400
		}
		timer := time.NewTimer(time.Duration(remMs) * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

func (m *assistantManager) flushPreRoll() {
	m.tapMu.Lock()
	m.preRoll = m.preRoll[:0]
	m.speechFrames = 0
	m.vadSpeaking = false
	m.tapMu.Unlock()
}

func (m *assistantManager) isUsingSpeechSock() bool {
	m.tapMu.Lock()
	v := m.usingSpeechSock
	m.tapMu.Unlock()
	return v
}

func (m *assistantManager) statusPhase() string {
	m.mu.Lock()
	p := m.status.Phase
	m.mu.Unlock()
	return p
}

func (m *assistantManager) steerSessionBeam(preferred int) {
	beam := preferred
	if beam < 0 || beam > 3 {
		beam = currentWakeSpeechBeam(time.Now())
	}
	m.mu.Lock()
	if beam >= 0 && beam <= 3 {
		m.sessionBeam = beam
	} else {
		beam = m.sessionBeam
	}
	m.mu.Unlock()
	if beam >= 0 && beam <= 3 {
		setLVASpeechBeam(beam)
	}
}

func defaultAIAssistantConfig() aiAssistantConfig {
	return aiAssistantConfig{
		Provider:             assistantProviderHA,
		SystemPrompt:         "你是一个智能音箱语音助手，请用简洁、自然、口语化的中文回答，不要使用 Markdown 符号、列表编号或表情符号。",
		ContinuousEnabled:    true,
		ContinuousTimeoutSec: 15,
		MaxHistoryTurns:      12,
		BargeInEnabled:       true,
		BargeInSensitivity:   "medium",
		BackchannelWords:     "嗯,啊,哦,噢,好,好的,行,对,对的,是的,明白,了解,继续,嗯嗯,好好,收到",
		Bailian: bailianConfig{
			BaseURL:  "https://dashscope.aliyuncs.com/compatible-mode/v1",
			WSURL:    "wss://dashscope.aliyuncs.com/api-ws/v1/inference",
			Model:    "qwen4-max",
			ASRModel: "fun-asr-realtime",
			TTSModel: "cosyvoice-v3-flash",
			TTSVoice: "longanyang",
		},
		DeepSeek: deepseekConfig{
			BaseURL:   "https://api.deepseek.com",
			Model:     "deepseek-chat",
			TTSVoice:  "stella",
			FastJudge: true,
		},
		Lingxin: lingxinConfig{
			WSURL:         "wss://eagent.edu-aliyun.com/gw/ws/open/api/v1/unifiedAccess",
			AudioFormat:   "auto",
			FlowControlKB: 0,
		},
		Custom: defaultCustomAssistantConfig(),
	}
}

func normalizeAssistantConfig(in aiAssistantConfig) (aiAssistantConfig, error) {
	def := defaultAIAssistantConfig()
	switch strings.TrimSpace(in.Provider) {
	case "", assistantProviderHA:
		in.Provider = assistantProviderHA
	case assistantProviderBailian, assistantProviderDeepSeek, assistantProviderLingxin, assistantProviderCustom:
	default:
		return in, errors.New("unsupported voice assistant provider")
	}
	if strings.TrimSpace(in.SystemPrompt) == "" {
		in.SystemPrompt = def.SystemPrompt
	}
	if in.ContinuousTimeoutSec <= 0 {
		in.ContinuousTimeoutSec = def.ContinuousTimeoutSec
	} else if in.ContinuousTimeoutSec < 5 {
		in.ContinuousTimeoutSec = 5
	} else if in.ContinuousTimeoutSec > 120 {
		in.ContinuousTimeoutSec = 120
	}
	if in.MaxHistoryTurns <= 0 {
		in.MaxHistoryTurns = def.MaxHistoryTurns
	} else if in.MaxHistoryTurns < 2 {
		in.MaxHistoryTurns = 2
	} else if in.MaxHistoryTurns > 30 {
		in.MaxHistoryTurns = 30
	}
	switch in.BargeInSensitivity {
	case "low", "medium", "high":
	default:
		in.BargeInSensitivity = def.BargeInSensitivity
	}
	if strings.TrimSpace(in.BackchannelWords) == "" {
		in.BackchannelWords = def.BackchannelWords
	}

	in.Bailian.APIKey = strings.TrimSpace(in.Bailian.APIKey)
	in.Bailian.WorkspaceID = strings.TrimSpace(in.Bailian.WorkspaceID)
	if strings.TrimSpace(in.Bailian.BaseURL) == "" {
		in.Bailian.BaseURL = def.Bailian.BaseURL
	}
	in.Bailian.BaseURL = strings.TrimRight(strings.TrimSpace(in.Bailian.BaseURL), "/")
	if strings.TrimSpace(in.Bailian.WSURL) == "" {
		in.Bailian.WSURL = def.Bailian.WSURL
	}
	if strings.TrimSpace(in.Bailian.Model) == "" {
		in.Bailian.Model = def.Bailian.Model
	}
	if strings.TrimSpace(in.Bailian.ASRModel) == "" {
		in.Bailian.ASRModel = def.Bailian.ASRModel
	}
	if strings.TrimSpace(in.Bailian.TTSModel) == "" {
		in.Bailian.TTSModel = def.Bailian.TTSModel
	}
	if strings.TrimSpace(in.Bailian.TTSVoice) == "" {
		in.Bailian.TTSVoice = def.Bailian.TTSVoice
	}

	in.DeepSeek.APIKey = strings.TrimSpace(in.DeepSeek.APIKey)
	if strings.TrimSpace(in.DeepSeek.BaseURL) == "" {
		in.DeepSeek.BaseURL = def.DeepSeek.BaseURL
	}
	in.DeepSeek.BaseURL = strings.TrimRight(strings.TrimSpace(in.DeepSeek.BaseURL), "/")
	if strings.TrimSpace(in.DeepSeek.Model) == "" {
		in.DeepSeek.Model = def.DeepSeek.Model
	}
	if in.DeepSeek.TTSVoice != "stella" && in.DeepSeek.TTSVoice != "tide" {
		in.DeepSeek.TTSVoice = def.DeepSeek.TTSVoice
	}

	in.Lingxin.AppID = strings.TrimSpace(in.Lingxin.AppID)
	in.Lingxin.AppKey = strings.TrimSpace(in.Lingxin.AppKey)
	in.Lingxin.SN = strings.TrimSpace(in.Lingxin.SN)
	in.Lingxin.AIAppCode = strings.TrimSpace(in.Lingxin.AIAppCode)
	if strings.TrimSpace(in.Lingxin.WSURL) == "" {
		in.Lingxin.WSURL = def.Lingxin.WSURL
	}
	switch in.Lingxin.AudioFormat {
	case "auto", "mp3", "pcm16k":
	default:
		in.Lingxin.AudioFormat = def.Lingxin.AudioFormat
	}
	switch in.Lingxin.FlowControlKB {
	case 0, 32, 64, 128, 256:
	default:
		in.Lingxin.FlowControlKB = 0
	}

	in.Custom.ASRBaseURL = strings.TrimRight(strings.TrimSpace(in.Custom.ASRBaseURL), "/")
	if in.Custom.ASRBaseURL == "" {
		in.Custom.ASRBaseURL = def.Custom.ASRBaseURL
	}
	in.Custom.ASRAPIKey = strings.TrimSpace(in.Custom.ASRAPIKey)
	in.Custom.ASRModel = strings.TrimSpace(in.Custom.ASRModel)
	if in.Custom.ASRModel == "" {
		in.Custom.ASRModel = def.Custom.ASRModel
	}
	in.Custom.ASRLanguage = strings.TrimSpace(in.Custom.ASRLanguage)

	in.Custom.LLMBaseURL = strings.TrimRight(strings.TrimSpace(in.Custom.LLMBaseURL), "/")
	if in.Custom.LLMBaseURL == "" {
		in.Custom.LLMBaseURL = def.Custom.LLMBaseURL
	}
	in.Custom.LLMAPIKey = strings.TrimSpace(in.Custom.LLMAPIKey)
	in.Custom.LLMModel = strings.TrimSpace(in.Custom.LLMModel)
	if in.Custom.LLMModel == "" {
		in.Custom.LLMModel = def.Custom.LLMModel
	}

	in.Custom.TTSBaseURL = strings.TrimRight(strings.TrimSpace(in.Custom.TTSBaseURL), "/")
	if in.Custom.TTSBaseURL == "" {
		in.Custom.TTSBaseURL = def.Custom.TTSBaseURL
	}
	in.Custom.TTSAPIKey = strings.TrimSpace(in.Custom.TTSAPIKey)
	in.Custom.TTSModel = strings.TrimSpace(in.Custom.TTSModel)
	if in.Custom.TTSModel == "" {
		in.Custom.TTSModel = def.Custom.TTSModel
	}
	in.Custom.TTSVoice = strings.TrimSpace(in.Custom.TTSVoice)
	if in.Custom.TTSVoice == "" {
		in.Custom.TTSVoice = def.Custom.TTSVoice
	}
	switch strings.ToLower(strings.TrimSpace(in.Custom.TTSFormat)) {
	case "pcm", "mp3", "wav":
		in.Custom.TTSFormat = strings.ToLower(strings.TrimSpace(in.Custom.TTSFormat))
	default:
		in.Custom.TTSFormat = def.Custom.TTSFormat
	}
	switch in.Custom.TTSSampleRate {
	case 16000, 22050, 24000, 32000, 44100, 48000:
	default:
		in.Custom.TTSSampleRate = def.Custom.TTSSampleRate
	}
	if in.Custom.TTSSpeed < 0.5 || in.Custom.TTSSpeed > 2.0 {
		in.Custom.TTSSpeed = def.Custom.TTSSpeed
	}
	return in, nil
}

func maskSecret(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	if len(s) <= 8 {
		return "****"
	}
	return s[:3] + "****" + s[len(s)-4:]
}

func (m *assistantManager) loadFromDisk() {
	def := defaultAIAssistantConfig()
	if b, err := os.ReadFile(filepath.Join(configDir, assistantConfigFileName)); err == nil {
		var saved aiAssistantConfig
		wrapped := struct {
			*aiAssistantConfig
			ContinuousEnabled *bool `json:"continuousEnabled"`
		}{aiAssistantConfig: &saved}
		if json.Unmarshal(b, &wrapped) == nil {
			if wrapped.ContinuousEnabled == nil {
				saved.ContinuousEnabled = true
			} else {
				saved.ContinuousEnabled = *wrapped.ContinuousEnabled
			}
			if norm, err := normalizeAssistantConfig(saved); err == nil {
				def = norm
			}
		}
	}
	var hist []aiChatMessage
	if b, err := os.ReadFile(filepath.Join(configDir, assistantHistoryFileName)); err == nil {
		_ = json.Unmarshal(b, &hist)
		if len(hist) > maxStoredTurns {
			hist = hist[len(hist)-maxStoredTurns:]
		}
	}
	var seq lingxinSeqState
	if b, err := os.ReadFile(filepath.Join(configDir, lingxinSeqFileName)); err == nil {
		_ = json.Unmarshal(b, &seq)
	}

	m.mu.Lock()
	m.cfg = def
	m.history = hist
	m.lingxinSess = seq.SessionID
	m.lingxinRnd = seq.RoundID
	m.status.Provider = def.Provider
	m.status.Enabled = def.Provider != assistantProviderHA
	m.status.LingxinSessionSeq = seq.SessionID
	m.status.LingxinRoundSeq = seq.RoundID
	m.mu.Unlock()
	m.syncCloudFlagFile(def.Provider != assistantProviderHA)
}

func (m *assistantManager) syncCloudFlagFile(active bool) {
	if assistantFlagFile == "" {
		return
	}
	if active {
		_ = os.WriteFile(assistantFlagFile, []byte("1\n"), 0644)
	} else {
		_ = os.Remove(assistantFlagFile)
	}
}

func startAIAssistant() {
	if !aiAssistant.started.CompareAndSwap(false, true) {
		return
	}
	aiAssistant.loadFromDisk()
	go aiAssistant.pcmTapLoop()
	go aiAssistant.watchWakeLoop()
}

func aiAssistantActive() bool {
	if model != "CMCC-S1" {
		return false
	}
	aiAssistant.mu.Lock()
	active := aiAssistant.cfg.Provider != assistantProviderHA
	aiAssistant.mu.Unlock()
	return active
}

func aiAssistantPhase() string {
	aiAssistant.mu.Lock()
	phase := aiAssistant.status.Phase
	aiAssistant.mu.Unlock()
	if phase == "" {
		return "idle"
	}
	return phase
}

func (m *assistantManager) configCopy() aiAssistantConfig {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.cfg
}

func (m *assistantManager) setPhase(phase string) {
	m.mu.Lock()
	m.status.Phase = phase
	m.mu.Unlock()
}

func (m *assistantManager) setConnected(v bool) {
	m.mu.Lock()
	m.status.Connected = v
	m.mu.Unlock()
}

func (m *assistantManager) setLiveUser(text string) {
	m.mu.Lock()
	m.status.LiveUserText = text
	m.mu.Unlock()
}

func (m *assistantManager) setLiveAssistant(text string) {
	m.mu.Lock()
	m.status.LiveAssistantText = text
	m.mu.Unlock()
}

func (m *assistantManager) setError(err error) {
	m.mu.Lock()
	if err == nil {
		m.status.LastError = ""
		m.status.LastErrorAt = 0
	} else {
		m.status.LastError = err.Error()
		m.status.LastErrorAt = time.Now().Unix()
		m.status.Phase = "error"
	}
	m.mu.Unlock()
}

func (m *assistantManager) incBargeIn() {
	m.mu.Lock()
	m.status.BargeInCount++
	m.mu.Unlock()
}

func (m *assistantManager) incTurn() int {
	m.mu.Lock()
	m.status.CurrentTurn++
	n := m.status.CurrentTurn
	m.mu.Unlock()
	return n
}

func (m *assistantManager) appendHistory(msg aiChatMessage) {
	if strings.TrimSpace(msg.Text) == "" {
		return
	}
	if msg.ID == "" {
		msg.ID = randomID()
	}
	if msg.Timestamp == 0 {
		msg.Timestamp = time.Now().Unix()
	}
	m.mu.Lock()
	m.history = append(m.history, msg)
	if len(m.history) > maxStoredTurns {
		m.history = append([]aiChatMessage(nil), m.history[len(m.history)-maxStoredTurns:]...)
	}
	snap := append([]aiChatMessage(nil), m.history...)
	m.mu.Unlock()
	if b, err := json.MarshalIndent(snap, "", "  "); err == nil {
		_ = saveSetting(assistantHistoryFileName, append(b, '\n'))
	}
}

// dropLastUserMessage removes trailing unanswered user message(s) (e.g., "闭嘴" / "退下")
// after a silent end_conversation tool call so future turns are never poisoned by them.
func (m *assistantManager) dropLastUserMessage() {
	m.mu.Lock()
	changed := false
	for len(m.history) > 0 && m.history[len(m.history)-1].Role == "user" {
		m.history = m.history[:len(m.history)-1]
		changed = true
	}
	if !changed {
		m.mu.Unlock()
		return
	}
	snap := append([]aiChatMessage(nil), m.history...)
	m.mu.Unlock()
	if b, err := json.MarshalIndent(snap, "", "  "); err == nil {
		_ = saveSetting(assistantHistoryFileName, append(b, '\n'))
	}
}

func (m *assistantManager) clearHistory() error {
	m.mu.Lock()
	m.history = nil
	m.status.LiveUserText = ""
	m.status.LiveAssistantText = ""
	m.mu.Unlock()
	return saveSetting(assistantHistoryFileName, []byte("[]\n"))
}

func (m *assistantManager) setCurrentSpeaker(v voiceprintVerdict) {
	label := voicePrint.SpeakerLabelForMessage(v)
	m.mu.Lock()
	m.sessionSpeaker = v
	m.status.CurrentSpeaker = label
	if v.Active {
		m.status.CurrentSpeakerScore = v.Score
	} else {
		m.status.CurrentSpeakerScore = 0
	}
	m.mu.Unlock()
}

func (m *assistantManager) currentSpeaker() (voiceprintVerdict, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.sessionSpeaker, m.sessionBypassSV
}

// peakFrameRMSDbfs returns the maximum 16 ms frame RMS level in dBFS across pcm.
func peakFrameRMSDbfs(pcm []byte) float64 {
	best := -96.0
	for off := 0; off+pcmFrameBytes <= len(pcm); off += pcmFrameBytes {
		if d := frameRMSDbfs(pcm[off : off+pcmFrameBytes]); d > best {
			best = d
		}
	}
	return best
}

func (m *assistantManager) verifyTurnPCM(pcm []byte, firstTurn bool) (voiceprintVerdict, bool) {
	cur, bypass := m.currentSpeaker()
	if bypass || !voicePrint.hasActivePolicy() {
		return cur, true
	}
	checkPCM := pcm
	if firstTurn && cur.GreyZone {
		if _, wakePCM, err := svLastWakePCM(); err == nil && len(wakePCM) > 0 {
			combined := make([]byte, 0, len(wakePCM)+len(pcm))
			combined = append(combined, wakePCM...)
			combined = append(combined, pcm...)
			checkPCM = combined
		}
	}
	if len(checkPCM) < 6400 {
		return cur, cur.Allowed || !cur.Active
	}
	v := voicePrint.VerifyPCM(checkPCM, 2, "assistant-turn")
	if !v.Allowed {
		peak := peakFrameRMSDbfs(pcm)
		if !firstTurn && peak < -43.0 {
			log.Printf("AI assistant follow-up ambient noise ignored (score=%.3f, peak=%.1f dBFS)", v.Score, peak)
			return v, false
		}
		log.Printf("AI assistant turn rejected by voiceprint: %s (score=%.3f, peak=%.1f dBFS)", v.Reason, v.Score, peak)
		voicePrint.TriggerRejectFeedbackWait()
		return v, false
	}
	m.setCurrentSpeaker(v)
	return v, true
}

func (m *assistantManager) buildChatMessages(systemPrompt string, maxTurns int, userText string) []chatMsg {
	speaker, _ := m.currentSpeaker()
	sys := voicePrint.FormatSystemPrompt(systemPrompt, speaker)
	if clockCtx := formatAssistantClockContext(time.Now()); clockCtx != "" {
		if strings.TrimSpace(sys) != "" {
			sys = strings.TrimSpace(sys) + "\n\n" + clockCtx
		} else {
			sys = clockCtx
		}
	}
	msgs := []chatMsg{}
	if sp := strings.TrimSpace(sys); sp != "" {
		msgs = append(msgs, chatMsg{Role: "system", Content: sp})
	}
	m.mu.Lock()
	hist := append([]aiChatMessage(nil), m.history...)
	m.mu.Unlock()
	limit := maxTurns * 2
	if limit > 0 && len(hist) > limit {
		hist = hist[len(hist)-limit:]
	}
	inject := voicePrint.configSnapshot().InjectSpeakerContext
	for _, h := range hist {
		if h.Role == "user" || h.Role == "assistant" {
			content := h.Text
			if h.Role == "user" && inject && h.SpeakerName != "" {
				content = fmt.Sprintf("[当前说话人: %s] %s", h.SpeakerName, h.Text)
			}
			msgs = append(msgs, chatMsg{Role: h.Role, Content: content})
		}
	}
	if strings.TrimSpace(userText) != "" {
		content := userText
		if label := voicePrint.SpeakerLabelForMessage(speaker); label != "" {
			content = fmt.Sprintf("[当前说话人: %s] %s", label, userText)
		}
		msgs = append(msgs, chatMsg{Role: "user", Content: content})
	}
	return msgs
}

func (m *assistantManager) maskedPayload() map[string]any {
	m.mu.Lock()
	cfg := m.cfg
	st := m.status
	hist := make([]aiChatMessage, len(m.history))
	copy(hist, m.history)
	lingSess := m.lingxinSess
	lingRnd := m.lingxinRnd
	m.mu.Unlock()

	m.tapMu.Lock()
	st.PCMConnected = m.tapConnected
	st.VADSpeaking = m.vadSpeaking
	st.VADDbfs = math.Round(m.vadDbfs*10) / 10
	m.tapMu.Unlock()

	st.LingxinSessionSeq = lingSess
	st.LingxinRoundSeq = lingRnd

	cfgView := map[string]any{
		"provider":             cfg.Provider,
		"systemPrompt":         cfg.SystemPrompt,
		"continuousEnabled":    cfg.ContinuousEnabled,
		"continuousTimeoutSec": cfg.ContinuousTimeoutSec,
		"maxHistoryTurns":      cfg.MaxHistoryTurns,
		"bargeInEnabled":       cfg.BargeInEnabled,
		"bargeInSensitivity":   cfg.BargeInSensitivity,
		"backchannelWords":     cfg.BackchannelWords,
		"bailian": map[string]any{
			"apiKeySet":   cfg.Bailian.APIKey != "",
			"apiKeyMask":  maskSecret(cfg.Bailian.APIKey),
			"workspaceId": cfg.Bailian.WorkspaceID,
			"baseUrl":     cfg.Bailian.BaseURL,
			"wsUrl":       cfg.Bailian.WSURL,
			"model":       cfg.Bailian.Model,
			"asrModel":    cfg.Bailian.ASRModel,
			"ttsModel":    cfg.Bailian.TTSModel,
			"ttsVoice":    cfg.Bailian.TTSVoice,
		},
		"deepseek": map[string]any{
			"apiKeySet":     cfg.DeepSeek.APIKey != "",
			"apiKeyMask":    maskSecret(cfg.DeepSeek.APIKey),
			"baseUrl":       cfg.DeepSeek.BaseURL,
			"model":         cfg.DeepSeek.Model,
			"ttsVoice":      cfg.DeepSeek.TTSVoice,
			"useBailianAsr": cfg.DeepSeek.UseBailianASR,
			"fastJudge":     cfg.DeepSeek.FastJudge,
		},
		"lingxin": map[string]any{
			"appId":         cfg.Lingxin.AppID,
			"appKeySet":     cfg.Lingxin.AppKey != "",
			"appKeyMask":    maskSecret(cfg.Lingxin.AppKey),
			"sn":            cfg.Lingxin.SN,
			"aiAppCode":     cfg.Lingxin.AIAppCode,
			"wsUrl":         cfg.Lingxin.WSURL,
			"audioFormat":   cfg.Lingxin.AudioFormat,
			"flowControlKb": cfg.Lingxin.FlowControlKB,
		},
		"custom": map[string]any{
			"asrBaseUrl":    cfg.Custom.ASRBaseURL,
			"asrApiKeySet":  cfg.Custom.ASRAPIKey != "",
			"asrApiKeyMask": maskSecret(cfg.Custom.ASRAPIKey),
			"asrModel":      cfg.Custom.ASRModel,
			"asrLanguage":   cfg.Custom.ASRLanguage,
			"llmBaseUrl":    cfg.Custom.LLMBaseURL,
			"llmApiKeySet":  cfg.Custom.LLMAPIKey != "",
			"llmApiKeyMask": maskSecret(cfg.Custom.LLMAPIKey),
			"llmModel":      cfg.Custom.LLMModel,
			"ttsBaseUrl":    cfg.Custom.TTSBaseURL,
			"ttsApiKeySet":  cfg.Custom.TTSAPIKey != "",
			"ttsApiKeyMask": maskSecret(cfg.Custom.TTSAPIKey),
			"ttsModel":      cfg.Custom.TTSModel,
			"ttsVoice":      cfg.Custom.TTSVoice,
			"ttsFormat":     cfg.Custom.TTSFormat,
			"ttsSampleRate": cfg.Custom.TTSSampleRate,
			"ttsSpeed":      cfg.Custom.TTSSpeed,
		},
	}
	return map[string]any{
		"config":  cfgView,
		"status":  st,
		"history": hist,
	}
}

type assistantConfigPatch struct {
	Provider             *string `json:"provider"`
	SystemPrompt         *string `json:"systemPrompt"`
	ContinuousEnabled    *bool   `json:"continuousEnabled"`
	ContinuousTimeoutSec *int    `json:"continuousTimeoutSec"`
	MaxHistoryTurns      *int    `json:"maxHistoryTurns"`
	BargeInEnabled       *bool   `json:"bargeInEnabled"`
	BargeInSensitivity   *string `json:"bargeInSensitivity"`
	BackchannelWords     *string `json:"backchannelWords"`
	Bailian              *struct {
		APIKey      *string `json:"apiKey"`
		ClearAPIKey bool    `json:"clearApiKey"`
		WorkspaceID *string `json:"workspaceId"`
		BaseURL     *string `json:"baseUrl"`
		WSURL       *string `json:"wsUrl"`
		Model       *string `json:"model"`
		ASRModel    *string `json:"asrModel"`
		TTSModel    *string `json:"ttsModel"`
		TTSVoice    *string `json:"ttsVoice"`
	} `json:"bailian"`
	DeepSeek *struct {
		APIKey        *string `json:"apiKey"`
		ClearAPIKey   bool    `json:"clearApiKey"`
		BaseURL       *string `json:"baseUrl"`
		Model         *string `json:"model"`
		TTSVoice      *string `json:"ttsVoice"`
		UseBailianASR *bool   `json:"useBailianAsr"`
		FastJudge     *bool   `json:"fastJudge"`
	} `json:"deepseek"`
	Lingxin *struct {
		AppID         *string `json:"appId"`
		AppKey        *string `json:"appKey"`
		ClearAppKey   bool    `json:"clearAppKey"`
		SN            *string `json:"sn"`
		AIAppCode     *string `json:"aiAppCode"`
		WSURL         *string `json:"wsUrl"`
		AudioFormat   *string `json:"audioFormat"`
		FlowControlKB *int    `json:"flowControlKb"`
	} `json:"lingxin"`
	Custom *struct {
		ASRBaseURL     *string  `json:"asrBaseUrl"`
		ASRAPIKey      *string  `json:"asrApiKey"`
		ClearASRAPIKey bool     `json:"clearAsrApiKey"`
		ASRModel       *string  `json:"asrModel"`
		ASRLanguage    *string  `json:"asrLanguage"`
		LLMBaseURL     *string  `json:"llmBaseUrl"`
		LLMAPIKey      *string  `json:"llmApiKey"`
		ClearLLMAPIKey bool     `json:"clearLlmApiKey"`
		LLMModel       *string  `json:"llmModel"`
		TTSBaseURL     *string  `json:"ttsBaseUrl"`
		TTSAPIKey      *string  `json:"ttsApiKey"`
		ClearTTSAPIKey bool     `json:"clearTtsApiKey"`
		TTSModel       *string  `json:"ttsModel"`
		TTSVoice       *string  `json:"ttsVoice"`
		TTSFormat      *string  `json:"ttsFormat"`
		TTSSampleRate  *int     `json:"ttsSampleRate"`
		TTSSpeed       *float64 `json:"ttsSpeed"`
	} `json:"custom"`
}

func (m *assistantManager) updateConfig(patch assistantConfigPatch) (map[string]any, error) {
	m.mu.Lock()
	next := m.cfg
	m.mu.Unlock()

	if patch.Provider != nil {
		next.Provider = *patch.Provider
	}
	if patch.SystemPrompt != nil {
		next.SystemPrompt = *patch.SystemPrompt
	}
	if patch.ContinuousEnabled != nil {
		next.ContinuousEnabled = *patch.ContinuousEnabled
	}
	if patch.ContinuousTimeoutSec != nil {
		next.ContinuousTimeoutSec = *patch.ContinuousTimeoutSec
	}
	if patch.MaxHistoryTurns != nil {
		next.MaxHistoryTurns = *patch.MaxHistoryTurns
	}
	if patch.BargeInEnabled != nil {
		next.BargeInEnabled = *patch.BargeInEnabled
	}
	if patch.BargeInSensitivity != nil {
		next.BargeInSensitivity = *patch.BargeInSensitivity
	}
	if patch.BackchannelWords != nil {
		next.BackchannelWords = *patch.BackchannelWords
	}
	if p := patch.Bailian; p != nil {
		if p.ClearAPIKey {
			next.Bailian.APIKey = ""
		} else if p.APIKey != nil && strings.TrimSpace(*p.APIKey) != "" {
			next.Bailian.APIKey = *p.APIKey
		}
		if p.WorkspaceID != nil {
			next.Bailian.WorkspaceID = *p.WorkspaceID
		}
		if p.BaseURL != nil {
			next.Bailian.BaseURL = *p.BaseURL
		}
		if p.WSURL != nil {
			next.Bailian.WSURL = *p.WSURL
		}
		if p.Model != nil {
			next.Bailian.Model = *p.Model
		}
		if p.ASRModel != nil {
			next.Bailian.ASRModel = *p.ASRModel
		}
		if p.TTSModel != nil {
			next.Bailian.TTSModel = *p.TTSModel
		}
		if p.TTSVoice != nil {
			next.Bailian.TTSVoice = *p.TTSVoice
		}
	}
	if p := patch.DeepSeek; p != nil {
		if p.ClearAPIKey {
			next.DeepSeek.APIKey = ""
		} else if p.APIKey != nil && strings.TrimSpace(*p.APIKey) != "" {
			next.DeepSeek.APIKey = *p.APIKey
		}
		if p.BaseURL != nil {
			next.DeepSeek.BaseURL = *p.BaseURL
		}
		if p.Model != nil {
			next.DeepSeek.Model = *p.Model
		}
		if p.TTSVoice != nil {
			next.DeepSeek.TTSVoice = *p.TTSVoice
		}
		if p.UseBailianASR != nil {
			next.DeepSeek.UseBailianASR = *p.UseBailianASR
		}
		if p.FastJudge != nil {
			next.DeepSeek.FastJudge = *p.FastJudge
		}
	}
	if p := patch.Lingxin; p != nil {
		if p.AppID != nil {
			next.Lingxin.AppID = *p.AppID
		}
		if p.ClearAppKey {
			next.Lingxin.AppKey = ""
		} else if p.AppKey != nil && strings.TrimSpace(*p.AppKey) != "" {
			next.Lingxin.AppKey = *p.AppKey
		}
		if p.SN != nil {
			next.Lingxin.SN = *p.SN
		}
		if p.AIAppCode != nil {
			next.Lingxin.AIAppCode = *p.AIAppCode
		}
		if p.WSURL != nil {
			next.Lingxin.WSURL = *p.WSURL
		}
		if p.AudioFormat != nil {
			next.Lingxin.AudioFormat = *p.AudioFormat
		}
		if p.FlowControlKB != nil {
			next.Lingxin.FlowControlKB = *p.FlowControlKB
		}
	}
	if p := patch.Custom; p != nil {
		if p.ASRBaseURL != nil {
			next.Custom.ASRBaseURL = *p.ASRBaseURL
		}
		if p.ClearASRAPIKey {
			next.Custom.ASRAPIKey = ""
		} else if p.ASRAPIKey != nil && strings.TrimSpace(*p.ASRAPIKey) != "" {
			next.Custom.ASRAPIKey = *p.ASRAPIKey
		}
		if p.ASRModel != nil {
			next.Custom.ASRModel = *p.ASRModel
		}
		if p.ASRLanguage != nil {
			next.Custom.ASRLanguage = *p.ASRLanguage
		}
		if p.LLMBaseURL != nil {
			next.Custom.LLMBaseURL = *p.LLMBaseURL
		}
		if p.ClearLLMAPIKey {
			next.Custom.LLMAPIKey = ""
		} else if p.LLMAPIKey != nil && strings.TrimSpace(*p.LLMAPIKey) != "" {
			next.Custom.LLMAPIKey = *p.LLMAPIKey
		}
		if p.LLMModel != nil {
			next.Custom.LLMModel = *p.LLMModel
		}
		if p.TTSBaseURL != nil {
			next.Custom.TTSBaseURL = *p.TTSBaseURL
		}
		if p.ClearTTSAPIKey {
			next.Custom.TTSAPIKey = ""
		} else if p.TTSAPIKey != nil && strings.TrimSpace(*p.TTSAPIKey) != "" {
			next.Custom.TTSAPIKey = *p.TTSAPIKey
		}
		if p.TTSModel != nil {
			next.Custom.TTSModel = *p.TTSModel
		}
		if p.TTSVoice != nil {
			next.Custom.TTSVoice = *p.TTSVoice
		}
		if p.TTSFormat != nil {
			next.Custom.TTSFormat = *p.TTSFormat
		}
		if p.TTSSampleRate != nil {
			next.Custom.TTSSampleRate = *p.TTSSampleRate
		}
		if p.TTSSpeed != nil {
			next.Custom.TTSSpeed = *p.TTSSpeed
		}
	}

	norm, err := normalizeAssistantConfig(next)
	if err != nil {
		return nil, err
	}
	raw, err := json.MarshalIndent(norm, "", "  ")
	if err != nil {
		return nil, err
	}
	if err := saveSetting(assistantConfigFileName, append(raw, '\n')); err != nil {
		return nil, err
	}

	m.stopSession("config updated")
	m.mu.Lock()
	m.cfg = norm
	m.status.Provider = norm.Provider
	m.status.Enabled = norm.Provider != assistantProviderHA
	m.status.Phase = "idle"
	m.status.LastError = ""
	m.status.LastErrorAt = 0
	m.mu.Unlock()
	m.syncCloudFlagFile(norm.Provider != assistantProviderHA)
	return m.maskedPayload(), nil
}

// setContinuousSettings updates continuous-conversation mode and wait timeout
// live without aborting an in-flight voice turn (safe to call from tool calls).
func (m *assistantManager) setContinuousSettings(enabled *bool, timeoutSec *int) (aiAssistantConfig, error) {
	m.mu.Lock()
	next := m.cfg
	m.mu.Unlock()

	if enabled != nil {
		next.ContinuousEnabled = *enabled
	}
	if timeoutSec != nil {
		next.ContinuousTimeoutSec = *timeoutSec
	}
	norm, err := normalizeAssistantConfig(next)
	if err != nil {
		return next, err
	}
	raw, err := json.MarshalIndent(norm, "", "  ")
	if err != nil {
		return norm, err
	}
	if err := saveSetting(assistantConfigFileName, append(raw, '\n')); err != nil {
		return norm, err
	}
	m.mu.Lock()
	m.cfg = norm
	m.mu.Unlock()
	return norm, nil
}

func (m *assistantManager) pcmTapLoop() {
	frame := make([]byte, pcmFrameBytes)
	lastPath := ""
	for {
		var conn net.Conn
		var err error
		connectedPath := ""
		if c, e := net.DialTimeout("unix", assistantSpeechSockPath, 500*time.Millisecond); e == nil {
			conn, connectedPath = c, assistantSpeechSockPath
		} else if c, e2 := net.DialTimeout("unix", pcmTapSockPath, 500*time.Millisecond); e2 == nil {
			conn, connectedPath = c, pcmTapSockPath
		} else {
			err = e
		}
		if err != nil || conn == nil {
			m.tapMu.Lock()
			m.tapConnected = false
			m.usingSpeechSock = false
			m.vadSpeaking = false
			m.tapMu.Unlock()
			time.Sleep(500 * time.Millisecond)
			continue
		}
		isSpeech := connectedPath == assistantSpeechSockPath
		if connectedPath != lastPath {
			log.Printf("AI assistant PCM tap connected: %s (aec3=%v)", connectedPath, isSpeech)
			lastPath = connectedPath
		}
		m.tapMu.Lock()
		m.tapConnected = true
		m.usingSpeechSock = isSpeech
		m.tapMu.Unlock()
		frames := 0
		for {
			if _, err := io.ReadFull(conn, frame); err != nil {
				break
			}
			m.ingestPCMFrame(frame)
			frames++
			if !isSpeech && frames%300 == 0 {
				if _, statErr := os.Stat(assistantSpeechSockPath); statErr == nil {
					break
				}
			}
		}
		conn.Close()
		m.tapMu.Lock()
		m.tapConnected = false
		m.usingSpeechSock = false
		m.vadSpeaking = false
		m.tapMu.Unlock()
		time.Sleep(300 * time.Millisecond)
	}
}

func assistantVADThresholds(noiseFloorDbfs float64, sensitivity string) (startDbfs, stopDbfs float64) {
	if noiseFloorDbfs < -85.0 {
		noiseFloorDbfs = -85.0
	}
	if noiseFloorDbfs > -42.0 {
		noiseFloorDbfs = -42.0
	}
	margin := 11.0
	switch sensitivity {
	case "high":
		margin = 8.0
	case "low":
		margin = 15.0
	}
	startDbfs = noiseFloorDbfs + margin
	if startDbfs < -56.0 {
		startDbfs = -56.0
	}
	if startDbfs > -32.0 {
		startDbfs = -32.0
	}
	stopDbfs = startDbfs - 3.0
	return startDbfs, stopDbfs
}

func (m *assistantManager) currentNoiseFloorDbfs() float64 {
	m.tapMu.Lock()
	floor := m.vadNoiseFloor
	m.tapMu.Unlock()
	if floor == 0 {
		return -68.0
	}
	return floor
}

func frameRMSDbfs(pcm []byte) float64 {
	n := len(pcm) / 2
	if n == 0 {
		return -96.0
	}
	var sum float64
	for i := 0; i < n*2; i += 2 {
		s := float64(int16(binary.LittleEndian.Uint16(pcm[i : i+2]))) / 32768.0
		sum += s * s
	}
	rms := math.Sqrt(sum / float64(n))
	if rms < 1e-5 {
		return -96.0
	}
	return 20.0 * math.Log10(rms)
}

func (m *assistantManager) ingestPCMFrame(frame []byte) {
	cp := make([]byte, len(frame))
	copy(cp, frame)
	dbfs := frameRMSDbfs(cp)

	m.mu.Lock()
	sens := m.cfg.BargeInSensitivity
	m.mu.Unlock()

	inPlayback := m.isPlaybackWindow(time.Now())

	m.tapMu.Lock()
	if m.vadNoiseFloor == 0 {
		m.vadNoiseFloor = -68.0
	}
	startThresh, stopThresh := assistantVADThresholds(m.vadNoiseFloor, sens)
	if !inPlayback && !m.vadSpeaking && dbfs < startThresh-2.0 {
		m.vadNoiseFloor += 0.03 * (dbfs - m.vadNoiseFloor)
		startThresh, stopThresh = assistantVADThresholds(m.vadNoiseFloor, sens)
	}
	m.vadDbfs = dbfs
	activeThresh := startThresh
	if m.vadSpeaking {
		activeThresh = stopThresh
	}
	if dbfs >= activeThresh {
		m.speechFrames++
		if m.speechFrames >= 4 {
			m.vadSpeaking = true
		}
	} else {
		if m.speechFrames > 0 {
			m.speechFrames--
		}
		if m.speechFrames == 0 {
			m.vadSpeaking = false
		}
	}
	m.preRoll = append(m.preRoll, cp)
	if len(m.preRoll) > 25 {
		m.preRoll = m.preRoll[len(m.preRoll)-25:]
	}
	sub := m.tapSub
	m.tapMu.Unlock()

	if sub != nil {
		select {
		case sub <- cp:
		default:
			select {
			case <-sub:
			default:
			}
			select {
			case sub <- cp:
			default:
			}
		}
	}
}

func (m *assistantManager) subscribePCM(withPreRoll bool) (<-chan []byte, func()) {
	ch := make(chan []byte, 256)
	m.tapMu.Lock()
	if withPreRoll {
		for _, f := range m.preRoll {
			select {
			case ch <- f:
			default:
			}
		}
	}
	m.tapSub = ch
	m.tapMu.Unlock()
	cancel := func() {
		m.tapMu.Lock()
		if m.tapSub == ch {
			m.tapSub = nil
		}
		m.tapMu.Unlock()
	}
	return ch, cancel
}

func (m *assistantManager) watchWakeLoop() {
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for range ticker.C {
		st := readDaemonStatus()
		if st == nil {
			continue
		}
		if !m.wakeSeqInit {
			m.lastWakeSeq = st.MatchSeq
			m.wakeSeqInit = true
			continue
		}
		if st.MatchSeq < m.lastWakeSeq {
			m.lastWakeSeq = st.MatchSeq
			continue
		}
		if st.MatchSeq == m.lastWakeSeq {
			continue
		}
		m.lastWakeSeq = st.MatchSeq
		if voicePrint.isCapturing() {
			continue
		}
		cfg := m.configCopy()
		if cfg.Provider == assistantProviderHA {
			continue
		}
		wakeBeam := currentWakeSpeechBeam(time.Now())
		var wakeVerdict voiceprintVerdict
		if voicePrint.hasActivePolicy() {
			wakeVerdict = voicePrint.VerifyWakeOnce(st.MatchSeq, 2, "assistant-wake")
			if !wakeVerdict.Allowed {
				log.Printf("AI assistant wake rejected by voiceprint: %s (score=%.3f, ms=%d)", wakeVerdict.Reason, wakeVerdict.Score, wakeVerdict.LatencyMs)
				voicePrint.TriggerRejectFeedbackForSeq(st.MatchSeq)
				continue
			}
		}
		m.mu.Lock()
		m.status.LastWakeWord = st.LastMatch
		m.status.LastWakeAt = st.LastMatchAt
		curPhase := m.status.Phase
		m.mu.Unlock()
		if curPhase == "speaking" || curPhase == "thinking" {
			m.incBargeIn()
		}
		// Lock LVA's 4-mic beam to the wake direction before playing the wake
		// prompt so AEC3 converges on the active beam immediately.
		m.steerSessionBeam(wakeBeam)
		if playCMCCPromptSync(cmccWakePrompt) {
			m.markPlaybackTail(150 * time.Millisecond)
			time.Sleep(120 * time.Millisecond)
		}
		m.flushPreRoll()
		if err := m.startVoiceSessionWithSpeaker("wake", wakeVerdict); err != nil {
			log.Printf("AI assistant wake start failed: %v", err)
		}
	}
}

func (m *assistantManager) stopSession(reason string) {
	m.runMu.Lock()
	cancel := m.sessionStop
	done := m.sessionDone
	m.runMu.Unlock()

	if cancel != nil {
		cancel()
	}
	if done != nil {
		select {
		case <-done:
		case <-time.After(2 * time.Second):
		}
	}
	m.mu.Lock()
	m.status.ActiveSessionID = ""
	m.status.Connected = false
	m.status.LiveUserText = ""
	m.status.LiveAssistantText = ""
	if m.status.Phase != "error" || reason != "error" {
		m.status.Phase = "idle"
	}
	m.mu.Unlock()
}

func (m *assistantManager) startVoiceSession(trigger string) error {
	return m.startVoiceSessionWithSpeaker(trigger, voiceprintVerdict{Allowed: true})
}

func (m *assistantManager) startVoiceSessionWithSpeaker(trigger string, wakeVerdict voiceprintVerdict) error {
	cfg := m.configCopy()
	if cfg.Provider == assistantProviderHA {
		return errors.New("当前为 Home Assistant 模式，请先切换为云端语音助手")
	}
	if err := validateProviderCredentials(cfg); err != nil {
		m.setError(err)
		return err
	}
	m.stopSession("restart")

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	sid := randomID()[:12]
	bypass := (trigger == "button" && voicePrint.bypassButtonAllowed()) || trigger == "manual"

	m.runMu.Lock()
	m.sessionCtx = ctx
	m.sessionStop = cancel
	m.sessionDone = done
	m.runMu.Unlock()

	m.mu.Lock()
	m.sessionSpeaker = wakeVerdict
	m.sessionBypassSV = bypass
	m.status.CurrentSpeaker = voicePrint.SpeakerLabelForMessage(wakeVerdict)
	if wakeVerdict.Active {
		m.status.CurrentSpeakerScore = wakeVerdict.Score
	} else {
		m.status.CurrentSpeakerScore = 0
	}
	m.status.ActiveSessionID = sid
	m.status.LastError = ""
	m.status.LastErrorAt = 0
	m.status.LiveUserText = ""
	m.status.LiveAssistantText = ""
	m.status.Phase = "connecting"
	m.mu.Unlock()

	go func() {
		defer close(done)
		defer func() {
			m.runMu.Lock()
			if m.sessionDone == done {
				m.sessionCtx = nil
				m.sessionStop = nil
				m.sessionDone = nil
			}
			m.runMu.Unlock()
			m.mu.Lock()
			resetBeam := false
			if m.status.ActiveSessionID == sid {
				m.status.ActiveSessionID = ""
				m.status.Connected = false
				m.status.LiveUserText = ""
				m.status.LiveAssistantText = ""
				m.sessionBeam = -1
				resetBeam = true
				if m.status.Phase != "error" {
					m.status.Phase = "idle"
				}
			}
			m.mu.Unlock()
			if resetBeam {
				setLVASpeechBeam(-1)
			}
		}()

		var err error
		switch cfg.Provider {
		case assistantProviderBailian:
			err = m.runBailianVoiceSession(ctx, cfg)
		case assistantProviderDeepSeek:
			err = m.runDeepSeekVoiceSession(ctx, cfg)
		case assistantProviderLingxin:
			err = m.runLingxinVoiceSession(ctx, cfg)
		case assistantProviderCustom:
			err = m.runCustomVoiceSession(ctx, cfg)
		}
		if err != nil && ctx.Err() == nil {
			log.Printf("AI assistant (%s) %s error: %v", cfg.Provider, trigger, err)
			m.setError(err)
		}
	}()
	return nil
}

func (m *assistantManager) sendTextTurn(text string) error {
	text = strings.TrimSpace(text)
	if text == "" {
		return errors.New("请输入对话内容")
	}
	cfg := m.configCopy()
	if cfg.Provider == assistantProviderHA {
		return errors.New("Home Assistant 模式请使用系统唤醒页面或语音控制")
	}
	if cfg.Provider == assistantProviderLingxin {
		return errors.New("阿里云灵芯全双工仅支持语音流对话，请点击「开始聆听」或使用唤醒词")
	}
	if err := validateProviderCredentials(cfg); err != nil {
		m.setError(err)
		return err
	}
	m.stopSession("send-text")

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	sid := randomID()[:12]

	m.runMu.Lock()
	m.sessionCtx = ctx
	m.sessionStop = cancel
	m.sessionDone = done
	m.runMu.Unlock()

	m.mu.Lock()
	m.status.ActiveSessionID = sid
	m.status.LastError = ""
	m.status.LastErrorAt = 0
	m.status.LiveUserText = text
	m.status.LiveAssistantText = ""
	m.status.Phase = "thinking"
	m.mu.Unlock()

	go func() {
		defer close(done)
		defer func() {
			m.runMu.Lock()
			if m.sessionDone == done {
				m.sessionCtx = nil
				m.sessionStop = nil
				m.sessionDone = nil
			}
			m.runMu.Unlock()
			m.mu.Lock()
			resetBeam := false
			if m.status.ActiveSessionID == sid {
				m.status.ActiveSessionID = ""
				m.status.Connected = false
				m.status.LiveUserText = ""
				m.status.LiveAssistantText = ""
				m.sessionBeam = -1
				resetBeam = true
				if m.status.Phase != "error" {
					m.status.Phase = "idle"
				}
			}
			m.mu.Unlock()
			if resetBeam {
				setLVASpeechBeam(-1)
			}
		}()

		var err error
		switch cfg.Provider {
		case assistantProviderBailian:
			_, err = m.executeBailianTurn(ctx, cfg, text)
		case assistantProviderDeepSeek:
			_, err = m.executeDeepSeekTurn(ctx, cfg, text)
		case assistantProviderCustom:
			_, err = m.executeCustomTurn(ctx, cfg, text)
		}
		if err != nil && ctx.Err() == nil {
			log.Printf("AI assistant (%s) send-text error: %v", cfg.Provider, err)
			m.setError(err)
		}
	}()
	return nil
}

func validateProviderCredentials(cfg aiAssistantConfig) error {
	switch cfg.Provider {
	case assistantProviderBailian:
		if cfg.Bailian.APIKey == "" {
			return errors.New("请先填写阿里云百炼 API Key")
		}
	case assistantProviderDeepSeek:
		if cfg.DeepSeek.APIKey == "" {
			return errors.New("请先填写 DeepSeek API Key")
		}
	case assistantProviderLingxin:
		if cfg.Lingxin.AppID == "" || cfg.Lingxin.AppKey == "" || cfg.Lingxin.SN == "" || cfg.Lingxin.AIAppCode == "" {
			return errors.New("请先完整填写阿里云灵芯 AppID、AppKey、SN 和 AI App Code")
		}
	case assistantProviderCustom:
		if strings.TrimSpace(cfg.Custom.LLMBaseURL) == "" || strings.TrimSpace(cfg.Custom.LLMModel) == "" {
			return errors.New("请先填写自定义 LLM Base URL 和模型名称")
		}
		if strings.TrimSpace(cfg.Custom.TTSBaseURL) == "" {
			return errors.New("请先填写自定义流式 TTS API 地址")
		}
	}
	return nil
}

type bargeInDecision int

const (
	bargeInIgnore bargeInDecision = iota
	bargeInStop
	bargeInInterrupt
	bargeInAmbiguous
)

var stopWords = []string{
	"别说了", "不要说了", "闭嘴", "退下", "你走吧", "走吧", "下去吧", "跪安", "滚吧", "安静",
	"停止", "停下", "停一下", "暂停", "算了", "不用了", "没事了", "没你事了", "退出", "结束对话",
	"再见", "拜拜", "去休息吧",
	"stop", "cancel", "shut up", "quiet", "goodbye", "bye",
}

func stripPunctAndSpace(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if unicode.IsSpace(r) || unicode.IsPunct(r) || unicode.IsSymbol(r) {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

func isRepeatedOf(s, word string) bool {
	if word == "" || len(s) < len(word) {
		return false
	}
	for len(s) > 0 {
		if !strings.HasPrefix(s, word) {
			return false
		}
		s = s[len(word):]
	}
	return true
}

func evaluateSemanticBargeIn(text, backchannelCSV string) bargeInDecision {
	norm := stripPunctAndSpace(text)
	if norm == "" {
		return bargeInIgnore
	}
	for _, sw := range stopWords {
		if strings.Contains(norm, stripPunctAndSpace(sw)) {
			return bargeInStop
		}
	}
	for _, raw := range strings.Split(strings.ReplaceAll(backchannelCSV, "，", ","), ",") {
		w := stripPunctAndSpace(raw)
		if w == "" {
			continue
		}
		if norm == w || isRepeatedOf(norm, w) {
			return bargeInIgnore
		}
	}
	if len([]rune(norm)) >= 2 {
		return bargeInInterrupt
	}
	return bargeInAmbiguous
}

type textSentenceChunker struct {
	buf strings.Builder
}

func (c *textSentenceChunker) Push(delta string) []string {
	var out []string
	for _, r := range delta {
		c.buf.WriteRune(r)
		cur := c.buf.String()
		runes := []rune(cur)
		if len(runes) >= 28 || (len(runes) >= 6 && isSentenceBoundaryRune(r)) || (r == '\n' && len(strings.TrimSpace(cur)) > 0) {
			if trimmed := strings.TrimSpace(cur); trimmed != "" {
				out = append(out, trimmed)
			}
			c.buf.Reset()
		}
	}
	return out
}

func (c *textSentenceChunker) Flush() string {
	trimmed := strings.TrimSpace(c.buf.String())
	c.buf.Reset()
	return trimmed
}

func isSentenceBoundaryRune(r rune) bool {
	switch r {
	case '。', '！', '？', '!', '?', '；', ';', '，', ',':
		return true
	}
	return false
}

func encodePCM16WAV(pcm []byte, sampleRate int) []byte {
	hdr := make([]byte, 44+len(pcm))
	copy(hdr[0:4], "RIFF")
	binary.LittleEndian.PutUint32(hdr[4:8], uint32(36+len(pcm)))
	copy(hdr[8:12], "WAVE")
	copy(hdr[12:16], "fmt ")
	binary.LittleEndian.PutUint32(hdr[16:20], 16)
	binary.LittleEndian.PutUint16(hdr[20:22], 1)
	binary.LittleEndian.PutUint16(hdr[22:24], 1)
	binary.LittleEndian.PutUint32(hdr[24:28], uint32(sampleRate))
	binary.LittleEndian.PutUint32(hdr[28:32], uint32(sampleRate*2))
	binary.LittleEndian.PutUint16(hdr[32:34], 2)
	binary.LittleEndian.PutUint16(hdr[34:36], 16)
	copy(hdr[36:40], "data")
	binary.LittleEndian.PutUint32(hdr[40:44], uint32(len(pcm)))
	copy(hdr[44:], pcm)
	return hdr
}

func newUUID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

func streamOpenAIChat(ctx context.Context, client *http.Client, endpoint, apiKey, modelName string, messages []chatMsg, onDelta func(string) error) (string, error) {
	reqBody, err := json.Marshal(map[string]any{
		"model":    modelName,
		"messages": messages,
		"stream":   true,
	})
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(reqBody))
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+apiKey)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")

	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return "", fmt.Errorf("LLM HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	var full strings.Builder
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || !strings.HasPrefix(line, "data:") {
			continue
		}
		payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if payload == "[DONE]" {
			break
		}
		var evt struct {
			Choices []struct {
				Delta struct {
					Content          string `json:"content"`
					ReasoningContent string `json:"reasoning_content"`
				} `json:"delta"`
			} `json:"choices"`
			Error *struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal([]byte(payload), &evt) != nil {
			continue
		}
		if evt.Error != nil && evt.Error.Message != "" {
			return full.String(), errors.New(evt.Error.Message)
		}
		if len(evt.Choices) == 0 {
			continue
		}
		delta := evt.Choices[0].Delta.Content
		if delta == "" {
			continue
		}
		full.WriteString(delta)
		if onDelta != nil {
			if err := onDelta(delta); err != nil {
				return full.String(), err
			}
		}
	}
	if err := scanner.Err(); err != nil && ctx.Err() == nil {
		return full.String(), err
	}
	return full.String(), nil
}

type speakerAudioPlayer struct {
	mu           sync.Mutex
	format       string
	device       string
	pcmRate      int
	drainUntilMs atomic.Int64
	duck         atomic.Bool
	aborted      atomic.Bool
	started      bool

	probeBuf []byte
	aplayCmd *exec.Cmd
	aplayIn  io.WriteCloser
	ffCmd    *exec.Cmd
	ffIn     io.WriteCloser
	ffDone   chan error
	apDone   chan error
	writer   io.WriteCloser
}

func newSpeakerAudioPlayer(format, device string) *speakerAudioPlayer {
	if format == "" {
		format = "pcm24k"
	}
	return &speakerAudioPlayer{format: format, device: device}
}

func (p *speakerAudioPlayer) SetDuck(duck bool) {
	p.duck.Store(duck)
}

func (p *speakerAudioPlayer) DrainUntilUnixMilli() int64 {
	return p.drainUntilMs.Load()
}

func (p *speakerAudioPlayer) notePCMWritten(nBytes int) {
	if nBytes <= 0 || p.pcmRate <= 0 {
		return
	}
	durMs := int64(nBytes) * 1000 / int64(p.pcmRate*2)
	if durMs <= 0 {
		durMs = 10
	}
	nowMs := time.Now().UnixMilli()
	for {
		cur := p.drainUntilMs.Load()
		base := max(nowMs, cur)
		next := base + durMs
		if p.drainUntilMs.CompareAndSwap(cur, next) {
			aiAssistant.extendPlaybackUntil(next + 260) // +80ms dmix + 180ms room tail
			break
		}
	}
}

func (p *speakerAudioPlayer) startPipeline(mode string) error {
	rate := "24000"
	if mode == "pcm16k" {
		rate = "16000"
	} else if r, ok := strings.CutPrefix(mode, "pcm:"); ok && r != "" {
		rate = r
	}
	if parsed, err := strconv.Atoi(rate); err == nil && parsed > 0 {
		p.pcmRate = parsed
	} else {
		p.pcmRate = 24000
	}
	aplay := exec.Command("aplay", "-q", "-D", p.device, "-B", "80000", "-F", "20000", "-f", "S16_LE", "-r", rate, "-c", "1")
	apIn, err := aplay.StdinPipe()
	if err != nil {
		return err
	}
	if err := aplay.Start(); err != nil {
		apIn.Close()
		return err
	}
	p.aplayCmd = aplay
	p.aplayIn = apIn
	p.apDone = make(chan error, 1)
	go func() { p.apDone <- aplay.Wait() }()

	if mode == "mp3" {
		ff := exec.Command("ffmpeg", "-hide_banner", "-loglevel", "error", "-f", "mp3", "-i", "pipe:0", "-f", "s16le", "-ar", "24000", "-ac", "1", "pipe:1")
		ffIn, err := ff.StdinPipe()
		if err != nil {
			p.killLocked()
			return err
		}
		ffOut, err := ff.StdoutPipe()
		if err != nil {
			ffIn.Close()
			p.killLocked()
			return err
		}
		if err := ff.Start(); err != nil {
			ffIn.Close()
			ffOut.Close()
			p.killLocked()
			return err
		}
		p.ffCmd = ff
		p.ffIn = ffIn
		p.ffDone = make(chan error, 1)
		go func() {
			defer apIn.Close()
			buf := make([]byte, 4096)
			for {
				n, rerr := ffOut.Read(buf)
				if n > 0 {
					if writeErr := writeScaledPCM(apIn, buf[:n], &p.duck); writeErr != nil {
						break
					}
					p.notePCMWritten(n)
				}
				if rerr != nil {
					break
				}
			}
			p.ffDone <- ff.Wait()
		}()
		p.writer = ffIn
	} else {
		p.writer = apIn
	}
	p.started = true
	return nil
}

func writeScaledPCM(w io.Writer, pcm []byte, duck *atomic.Bool) error {
	audio, _ := cmccSnapshot()
	muted := model == "CMCC-S1" && (audio.MediaMuted || audio.Percent == 0)
	ducked := duck != nil && duck.Load()
	if !muted && !ducked {
		_, err := w.Write(pcm)
		return err
	}
	out := make([]byte, len(pcm))
	if muted {
		_, err := w.Write(out)
		return err
	}
	n := len(pcm) &^ 1
	for i := 0; i < n; i += 2 {
		s := int16(binary.LittleEndian.Uint16(pcm[i : i+2]))
		s = s / 5
		binary.LittleEndian.PutUint16(out[i:i+2], uint16(s))
	}
	if n < len(pcm) {
		out[n] = pcm[n]
	}
	_, err := w.Write(out)
	return err
}

func sniffAudioFormat(b []byte) string {
	if len(b) >= 3 && string(b[:3]) == "ID3" {
		return "mp3"
	}
	if len(b) >= 2 && b[0] == 0xFF && (b[1]&0xE0) == 0xE0 {
		return "mp3"
	}
	return "pcm16k"
}

func (p *speakerAudioPlayer) Write(chunk []byte) error {
	if len(chunk) == 0 || p.aborted.Load() {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.aborted.Load() {
		return errors.New("audio playback aborted")
	}
	if !p.started {
		mode := p.format
		if mode == "auto" {
			p.probeBuf = append(p.probeBuf, chunk...)
			if len(p.probeBuf) < 4 {
				return nil
			}
			mode = sniffAudioFormat(p.probeBuf)
			chunk = p.probeBuf
			p.probeBuf = nil
		}
		if err := p.startPipeline(mode); err != nil {
			return err
		}
		p.format = mode
	}
	if p.format == "mp3" {
		_, err := p.writer.Write(chunk)
		return err
	}
	err := writeScaledPCM(p.writer, chunk, &p.duck)
	if err == nil {
		p.notePCMWritten(len(chunk))
	}
	return err
}

func (p *speakerAudioPlayer) Finish(ctx context.Context) error {
	p.mu.Lock()
	if p.aborted.Load() {
		p.mu.Unlock()
		return context.Canceled
	}
	if !p.started && len(p.probeBuf) > 0 {
		mode := sniffAudioFormat(p.probeBuf)
		buf := p.probeBuf
		p.probeBuf = nil
		if err := p.startPipeline(mode); err != nil {
			p.mu.Unlock()
			return err
		}
		p.format = mode
		if mode == "mp3" {
			_, _ = p.writer.Write(buf)
		} else {
			if err := writeScaledPCM(p.writer, buf, &p.duck); err == nil {
				p.notePCMWritten(len(buf))
			}
		}
	}
	if p.writer != nil {
		_ = p.writer.Close()
		p.writer = nil
	}
	apDone := p.apDone
	ffDone := p.ffDone
	p.mu.Unlock()

	if ffDone != nil {
		select {
		case <-ffDone:
		case <-ctx.Done():
			p.Abort()
			return ctx.Err()
		}
	}
	if apDone != nil {
		select {
		case err := <-apDone:
			aiAssistant.markPlaybackTail(240 * time.Millisecond)
			return err
		case <-ctx.Done():
			p.Abort()
			return ctx.Err()
		}
	}
	aiAssistant.markPlaybackTail(240 * time.Millisecond)
	return nil
}

func (p *speakerAudioPlayer) killLocked() {
	if p.ffIn != nil {
		_ = p.ffIn.Close()
		p.ffIn = nil
	}
	if p.aplayIn != nil {
		_ = p.aplayIn.Close()
		p.aplayIn = nil
	}
	p.writer = nil
	if p.ffCmd != nil && p.ffCmd.Process != nil {
		_ = p.ffCmd.Process.Kill()
	}
	if p.aplayCmd != nil && p.aplayCmd.Process != nil {
		_ = p.aplayCmd.Process.Kill()
	}
}

func (p *speakerAudioPlayer) Abort() {
	p.aborted.Store(true)
	p.drainUntilMs.Store(time.Now().UnixMilli())
	p.mu.Lock()
	p.killLocked()
	apDone := p.apDone
	ffDone := p.ffDone
	p.mu.Unlock()
	aiAssistant.markPlaybackTail(160 * time.Millisecond)
	if ffDone != nil {
		select {
		case <-ffDone:
		case <-time.After(300 * time.Millisecond):
		}
	}
	if apDone != nil {
		select {
		case <-apDone:
		case <-time.After(300 * time.Millisecond):
		}
	}
}

func s1AssistantGetRoute(w http.ResponseWriter, r *http.Request) {
	reply(w, 200, aiAssistant.maskedPayload())
}

func s1AssistantConfigRoute(w http.ResponseWriter, r *http.Request) {
	if model != "CMCC-S1" {
		fail(w, 404, "voice assistant unavailable")
		return
	}
	if !strings.HasPrefix(strings.ToLower(r.Header.Get("Content-Type")), "application/json") {
		fail(w, 415, "JSON required")
		return
	}
	var patch assistantConfigPatch
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&patch); err != nil {
		fail(w, 400, "invalid JSON")
		return
	}
	res, err := aiAssistant.updateConfig(patch)
	if err != nil {
		fail(w, 400, err.Error())
		return
	}
	reply(w, 200, res)
}

func s1AssistantActionRoute(w http.ResponseWriter, r *http.Request) {
	if model != "CMCC-S1" {
		fail(w, 404, "voice assistant unavailable")
		return
	}
	if !strings.HasPrefix(strings.ToLower(r.Header.Get("Content-Type")), "application/json") {
		fail(w, 415, "JSON required")
		return
	}
	var req struct {
		Action string `json:"action"`
		Text   string `json:"text"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&req); err != nil {
		fail(w, 400, "invalid JSON")
		return
	}
	var err error
	switch req.Action {
	case "start":
		err = aiAssistant.startVoiceSession("manual")
	case "stop":
		aiAssistant.stopSession("manual")
	case "send-text":
		err = aiAssistant.sendTextTurn(req.Text)
	case "clear-history":
		err = aiAssistant.clearHistory()
	default:
		fail(w, 400, "unknown assistant action")
		return
	}
	if err != nil {
		fail(w, 400, err.Error())
		return
	}
	reply(w, 200, aiAssistant.maskedPayload())
}
