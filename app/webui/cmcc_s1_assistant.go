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

	assistantConfigFileName  = "ai-assistant.json"
	assistantHistoryFileName = "ai-assistant-history.json"
	lingxinSeqFileName       = "lingxin-seq.json"

	pcmFrameSamples = 256
	pcmFrameBytes   = pcmFrameSamples * 2
	maxStoredTurns  = 100
)

var (
	assistantFlagFile = "/run/cmcc-ai-assistant.active"
	pcmTapSockPath    = "/run/cmcc-sherpa-wake/pcm.sock"
	assistantPlayDev  = "cmcc_speaker"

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
	ContinuousTimeoutSec int            `json:"continuousTimeoutSec"`
	MaxHistoryTurns      int            `json:"maxHistoryTurns"`
	BargeInEnabled       bool           `json:"bargeInEnabled"`
	BargeInSensitivity   string         `json:"bargeInSensitivity"`
	BackchannelWords     string         `json:"backchannelWords"`
	Bailian              bailianConfig  `json:"bailian"`
	DeepSeek             deepseekConfig `json:"deepseek"`
	Lingxin              lingxinConfig  `json:"lingxin"`
}

type aiChatMessage struct {
	ID          string `json:"id"`
	Role        string `json:"role"`
	Provider    string `json:"provider"`
	Model       string `json:"model,omitempty"`
	Text        string `json:"text"`
	Interrupted bool   `json:"interrupted,omitempty"`
	Timestamp   int64  `json:"timestamp"`
	LatencyMs   int64  `json:"latencyMs,omitempty"`
}

type aiAssistantStatus struct {
	Enabled           bool    `json:"enabled"`
	Provider          string  `json:"provider"`
	Phase             string  `json:"phase"`
	Connected         bool    `json:"connected"`
	ActiveSessionID   string  `json:"activeSessionId,omitempty"`
	CurrentTurn       int     `json:"currentTurn"`
	BargeInCount      int     `json:"bargeInCount"`
	LastWakeWord      string  `json:"lastWakeWord,omitempty"`
	LastWakeAt        int64   `json:"lastWakeAt,omitempty"`
	LiveUserText      string  `json:"liveUserText,omitempty"`
	LiveAssistantText string  `json:"liveAssistantText,omitempty"`
	LastError         string  `json:"lastError,omitempty"`
	LastErrorAt       int64   `json:"lastErrorAt,omitempty"`
	PCMConnected      bool    `json:"pcmConnected"`
	VADSpeaking       bool    `json:"vadSpeaking"`
	VADDbfs           float64 `json:"vadDbfs"`
	LingxinSessionSeq int64   `json:"lingxinSessionSeq,omitempty"`
	LingxinRoundSeq   int64   `json:"lingxinRoundSeq,omitempty"`
}

type chatMsg struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type audioOutput interface {
	Write(chunk []byte) error
	SetDuck(duck bool)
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

	tapMu        sync.Mutex
	tapConnected bool
	vadSpeaking  bool
	vadDbfs      float64
	speechFrames int
	preRoll      [][]byte
	tapSub       chan []byte

	runMu       sync.Mutex
	sessionCtx  context.Context
	sessionStop context.CancelFunc
	sessionDone chan struct{}

	lingxinConnMu sync.Mutex
	started       atomic.Bool
	wakeSeqInit   bool
	lastWakeSeq   uint64
}

var aiAssistant = newAssistantManager()

func newAssistantManager() *assistantManager {
	m := &assistantManager{
		cfg: defaultAIAssistantConfig(),
		status: aiAssistantStatus{
			Provider: assistantProviderHA,
			Phase:    "idle",
		},
	}
	return m
}

func defaultAIAssistantConfig() aiAssistantConfig {
	return aiAssistantConfig{
		Provider:             assistantProviderHA,
		SystemPrompt:         "你是一个智能音箱语音助手，请用简洁、自然、口语化的中文回答，不要使用 Markdown 符号、列表编号或表情符号。",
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
	}
}

func normalizeAssistantConfig(in aiAssistantConfig) (aiAssistantConfig, error) {
	def := defaultAIAssistantConfig()
	switch strings.TrimSpace(in.Provider) {
	case "", assistantProviderHA:
		in.Provider = assistantProviderHA
	case assistantProviderBailian, assistantProviderDeepSeek, assistantProviderLingxin:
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
		if json.Unmarshal(b, &saved) == nil {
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

func (m *assistantManager) clearHistory() error {
	m.mu.Lock()
	m.history = nil
	m.status.LiveUserText = ""
	m.status.LiveAssistantText = ""
	m.mu.Unlock()
	return saveSetting(assistantHistoryFileName, []byte("[]\n"))
}

func (m *assistantManager) buildChatMessages(systemPrompt string, maxTurns int, userText string) []chatMsg {
	msgs := []chatMsg{}
	if sp := strings.TrimSpace(systemPrompt); sp != "" {
		msgs = append(msgs, chatMsg{Role: "system", Content: sp})
	}
	m.mu.Lock()
	hist := append([]aiChatMessage(nil), m.history...)
	m.mu.Unlock()
	limit := maxTurns * 2
	if limit > 0 && len(hist) > limit {
		hist = hist[len(hist)-limit:]
	}
	for _, h := range hist {
		if h.Role == "user" || h.Role == "assistant" {
			msgs = append(msgs, chatMsg{Role: h.Role, Content: h.Text})
		}
	}
	if strings.TrimSpace(userText) != "" {
		msgs = append(msgs, chatMsg{Role: "user", Content: userText})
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

func (m *assistantManager) pcmTapLoop() {
	frame := make([]byte, pcmFrameBytes)
	for {
		conn, err := net.DialTimeout("unix", pcmTapSockPath, time.Second)
		if err != nil {
			m.tapMu.Lock()
			m.tapConnected = false
			m.vadSpeaking = false
			m.tapMu.Unlock()
			time.Sleep(500 * time.Millisecond)
			continue
		}
		m.tapMu.Lock()
		m.tapConnected = true
		m.tapMu.Unlock()
		for {
			if _, err := io.ReadFull(conn, frame); err != nil {
				break
			}
			m.ingestPCMFrame(frame)
		}
		conn.Close()
		m.tapMu.Lock()
		m.tapConnected = false
		m.vadSpeaking = false
		m.tapMu.Unlock()
		time.Sleep(300 * time.Millisecond)
	}
}

func vadThresholdDbfs(sensitivity string) float64 {
	switch sensitivity {
	case "high":
		return -38.0
	case "low":
		return -26.0
	default:
		return -32.0
	}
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
	thresh := vadThresholdDbfs(sens)

	m.tapMu.Lock()
	m.vadDbfs = dbfs
	if dbfs >= thresh {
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
		cfg := m.configCopy()
		if cfg.Provider == assistantProviderHA {
			continue
		}
		m.mu.Lock()
		m.status.LastWakeWord = st.LastMatch
		m.status.LastWakeAt = st.LastMatchAt
		curPhase := m.status.Phase
		m.mu.Unlock()
		if curPhase == "speaking" || curPhase == "thinking" {
			m.incBargeIn()
		}
		go playCMCCPrompt("wake")
		if err := m.startVoiceSession("wake"); err != nil {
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

	m.runMu.Lock()
	m.sessionCtx = ctx
	m.sessionStop = cancel
	m.sessionDone = done
	m.runMu.Unlock()

	m.mu.Lock()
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
			if m.status.ActiveSessionID == sid {
				m.status.ActiveSessionID = ""
				m.status.Connected = false
				m.status.LiveUserText = ""
				m.status.LiveAssistantText = ""
				if m.status.Phase != "error" {
					m.status.Phase = "idle"
				}
			}
			m.mu.Unlock()
		}()

		var err error
		switch cfg.Provider {
		case assistantProviderBailian:
			err = m.runBailianVoiceSession(ctx, cfg)
		case assistantProviderDeepSeek:
			err = m.runDeepSeekVoiceSession(ctx, cfg)
		case assistantProviderLingxin:
			err = m.runLingxinVoiceSession(ctx, cfg)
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
			if m.status.ActiveSessionID == sid {
				m.status.ActiveSessionID = ""
				m.status.Connected = false
				m.status.LiveUserText = ""
				m.status.LiveAssistantText = ""
				if m.status.Phase != "error" {
					m.status.Phase = "idle"
				}
			}
			m.mu.Unlock()
		}()

		var err error
		switch cfg.Provider {
		case assistantProviderBailian:
			_, err = m.executeBailianTurn(ctx, cfg, text)
		case assistantProviderDeepSeek:
			_, err = m.executeDeepSeekTurn(ctx, cfg, text)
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
	"别说了", "不要说了", "闭嘴", "停止", "停下", "停一下", "暂停", "算了", "不用了", "退出",
	"stop", "cancel", "shut up", "quiet",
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
	mu      sync.Mutex
	format  string
	device  string
	duck    atomic.Bool
	aborted atomic.Bool
	started bool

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

func (p *speakerAudioPlayer) startPipeline(mode string) error {
	rate := "24000"
	if mode == "pcm16k" {
		rate = "16000"
	}
	aplay := exec.Command("aplay", "-q", "-D", p.device, "-f", "S16_LE", "-r", rate, "-c", "1")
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
	if !duck.Load() {
		_, err := w.Write(pcm)
		return err
	}
	out := make([]byte, len(pcm))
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
	return writeScaledPCM(p.writer, chunk, &p.duck)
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
			_ = writeScaledPCM(p.writer, buf, &p.duck)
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
			return err
		case <-ctx.Done():
			p.Abort()
			return ctx.Err()
		}
	}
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
	p.mu.Lock()
	p.killLocked()
	apDone := p.apDone
	ffDone := p.ffDone
	p.mu.Unlock()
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
