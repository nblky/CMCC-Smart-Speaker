// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime/multipart"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

type customAssistantConfig struct {
	ASRBaseURL    string  `json:"asrBaseUrl"`
	ASRAPIKey     string  `json:"asrApiKey,omitempty"`
	ASRModel      string  `json:"asrModel"`
	ASRLanguage   string  `json:"asrLanguage"`
	LLMBaseURL    string  `json:"llmBaseUrl"`
	LLMAPIKey     string  `json:"llmApiKey,omitempty"`
	LLMModel      string  `json:"llmModel"`
	TTSBaseURL    string  `json:"ttsBaseUrl"`
	TTSAPIKey     string  `json:"ttsApiKey,omitempty"`
	TTSModel      string  `json:"ttsModel"`
	TTSVoice      string  `json:"ttsVoice"`
	TTSFormat     string  `json:"ttsFormat"`     // pcm | mp3 | wav
	TTSSampleRate int     `json:"ttsSampleRate"` // 16000 | 24000 | 44100 | 48000
	TTSSpeed      float64 `json:"ttsSpeed"`      // 0.5 - 2.0
}

func defaultCustomAssistantConfig() customAssistantConfig {
	return customAssistantConfig{
		ASRBaseURL:    "https://api.openai.com/v1",
		ASRModel:      "whisper-1",
		ASRLanguage:   "zh",
		LLMBaseURL:    "https://api.openai.com/v1",
		LLMModel:      "gpt-4o-mini",
		TTSBaseURL:    "https://api.openai.com/v1",
		TTSModel:      "tts-1",
		TTSVoice:      "alloy",
		TTSFormat:     "pcm",
		TTSSampleRate: 24000,
		TTSSpeed:      1.0,
	}
}

func resolveOpenAIEndpoint(baseURL, defaultSuffix string) string {
	u := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if u == "" {
		return ""
	}
	lower := strings.ToLower(u)
	if strings.HasSuffix(lower, strings.ToLower(defaultSuffix)) {
		return u
	}
	// Preserve explicit custom endpoints such as /v1/tools/asr, /v1/tools/tts, /speech, /transcriptions.
	for _, explicit := range []string{"/audio/transcriptions", "/audio/speech", "/chat/completions", "/tools/asr", "/tools/tts"} {
		if strings.HasSuffix(lower, explicit) {
			return u
		}
	}
	return u + defaultSuffix
}

func customTranscribeWAV(ctx context.Context, cfg customAssistantConfig, wavBytes []byte) (string, error) {
	endpoint := resolveOpenAIEndpoint(cfg.ASRBaseURL, "/audio/transcriptions")
	if endpoint == "" {
		return "", errors.New("请先填写自定义 ASR API 地址")
	}
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	if strings.TrimSpace(cfg.ASRModel) != "" {
		if err := mw.WriteField("model", strings.TrimSpace(cfg.ASRModel)); err != nil {
			return "", err
		}
	}
	if strings.TrimSpace(cfg.ASRLanguage) != "" {
		if err := mw.WriteField("language", strings.TrimSpace(cfg.ASRLanguage)); err != nil {
			return "", err
		}
	}
	part, err := mw.CreateFormFile("file", "audio.wav")
	if err != nil {
		return "", err
	}
	if _, err := part.Write(wavBytes); err != nil {
		return "", err
	}
	if err := mw.Close(); err != nil {
		return "", err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, &body)
	if err != nil {
		return "", err
	}
	if key := strings.TrimSpace(cfg.ASRAPIKey); key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())

	resp, err := assistantHTTPClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("Custom ASR HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var parsed struct {
		Text   string `json:"text"`
		Result string `json:"result"`
		Data   struct {
			Text string `json:"text"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		txt := strings.TrimSpace(string(raw))
		if txt != "" && !strings.HasPrefix(txt, "<") {
			return txt, nil
		}
		return "", fmt.Errorf("Custom ASR parse: %w", err)
	}
	for _, cand := range []string{parsed.Text, parsed.Data.Text, parsed.Result} {
		if t := strings.TrimSpace(cand); t != "" {
			return t, nil
		}
	}
	return "", nil
}

type customTTSJob struct {
	ready chan struct{}
	resp  *http.Response
	err   error
}

// customStreamingTTS streams OpenAI-compatible HTTP /audio/speech responses
// sentence-by-sentence with 1-sentence prefetch and chunk-by-chunk playback
// directly into speakerAudioPlayer (never buffering the full response).
type customStreamingTTS struct {
	ctx      context.Context
	cancel   context.CancelFunc
	cfg      customAssistantConfig
	player   audioOutput
	endpoint string

	mu     sync.Mutex
	closed bool
	jobs   chan *customTTSJob
	sem    chan struct{}
	done   chan error
}

func customPlayerFormat(cfg customAssistantConfig) string {
	switch cfg.TTSFormat {
	case "mp3":
		return "mp3"
	default:
		rate := cfg.TTSSampleRate
		if rate <= 0 {
			rate = 24000
		}
		return "pcm:" + strconv.Itoa(rate)
	}
}

func newCustomStreamingTTS(ctx context.Context, cfg customAssistantConfig, player audioOutput) (*customStreamingTTS, error) {
	endpoint := resolveOpenAIEndpoint(cfg.TTSBaseURL, "/audio/speech")
	if endpoint == "" {
		return nil, errors.New("请先填写自定义 TTS API 地址")
	}
	cCtx, cancel := context.WithCancel(ctx)
	s := &customStreamingTTS{
		ctx:      cCtx,
		cancel:   cancel,
		cfg:      cfg,
		player:   player,
		endpoint: endpoint,
		jobs:     make(chan *customTTSJob, 24),
		sem:      make(chan struct{}, 2), // play current + prefetch next sentence concurrently
		done:     make(chan error, 1),
	}
	go s.drainLoop()
	return s, nil
}

func (s *customStreamingTTS) SendText(ctx context.Context, text string) error {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return errors.New("tts stream closed")
	}
	job := &customTTSJob{ready: make(chan struct{})}
	select {
	case s.jobs <- job:
	case <-ctx.Done():
		s.mu.Unlock()
		return ctx.Err()
	case <-s.ctx.Done():
		s.mu.Unlock()
		return s.ctx.Err()
	}
	s.mu.Unlock()

	go s.fetchSentence(job, text)
	return nil
}

func (s *customStreamingTTS) fetchSentence(job *customTTSJob, text string) {
	defer close(job.ready)
	select {
	case s.sem <- struct{}{}:
	case <-s.ctx.Done():
		job.err = s.ctx.Err()
		return
	}

	format := s.cfg.TTSFormat
	if format == "" {
		format = "pcm"
	}
	speed := s.cfg.TTSSpeed
	if speed < 0.5 || speed > 2.0 {
		speed = 1.0
	}
	payload := map[string]any{
		"model":           s.cfg.TTSModel,
		"input":           text,
		"voice":           s.cfg.TTSVoice,
		"response_format": format,
		"speed":           speed,
	}
	if format == "pcm" && s.cfg.TTSSampleRate > 0 {
		payload["sample_rate"] = s.cfg.TTSSampleRate
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		<-s.sem
		job.err = err
		return
	}
	req, err := http.NewRequestWithContext(s.ctx, http.MethodPost, s.endpoint, bytes.NewReader(raw))
	if err != nil {
		<-s.sem
		job.err = err
		return
	}
	if key := strings.TrimSpace(s.cfg.TTSAPIKey); key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "*/*")

	resp, err := assistantHTTPClient.Do(req)
	if err != nil {
		<-s.sem
		job.err = fmt.Errorf("Custom TTS request: %w", err)
		return
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		resp.Body.Close()
		<-s.sem
		job.err = fmt.Errorf("Custom TTS HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(errBody)))
		return
	}
	job.resp = resp
}

// stripWAVHeader trims an initial RIFF/WAVE header (up to the "data" payload)
// so streamed WAV sentences play cleanly as raw S16_LE PCM without clicks.
func stripWAVHeader(buf []byte) ([]byte, bool) {
	if len(buf) < 12 || string(buf[:4]) != "RIFF" || string(buf[8:12]) != "WAVE" {
		return buf, true
	}
	pos := 12
	for pos+8 <= len(buf) {
		chunkID := string(buf[pos : pos+4])
		chunkLen := int(buf[pos+4]) | int(buf[pos+5])<<8 | int(buf[pos+6])<<16 | int(buf[pos+7])<<24
		pos += 8
		if chunkID == "data" {
			return buf[pos:], true
		}
		if chunkLen < 0 || pos+chunkLen > len(buf) {
			return nil, false // need more header bytes
		}
		pos += chunkLen
		if chunkLen%2 == 1 && pos < len(buf) {
			pos++
		}
	}
	return nil, false
}

func (s *customStreamingTTS) streamBody(body io.ReadCloser) error {
	defer func() {
		body.Close()
		<-s.sem
	}()
	isPCM := s.cfg.TTSFormat != "mp3"
	needWAVStrip := s.cfg.TTSFormat == "wav"
	var headerBuf []byte
	var oddByte []byte
	chunk := make([]byte, 4096)

	for {
		n, rerr := body.Read(chunk)
		if n > 0 {
			data := chunk[:n]
			if needWAVStrip {
				headerBuf = append(headerBuf, data...)
				trimmed, ok := stripWAVHeader(headerBuf)
				if !ok {
					if len(headerBuf) > 4096 {
						// Fallback: not a standard WAV header; emit as-is.
						data = headerBuf
						headerBuf = nil
						needWAVStrip = false
					} else {
						if rerr != nil {
							break
						}
						continue
					}
				} else {
					data = trimmed
					headerBuf = nil
					needWAVStrip = false
				}
			}
			if isPCM && len(data) > 0 {
				if len(oddByte) == 1 {
					merged := make([]byte, 1+len(data))
					merged[0] = oddByte[0]
					copy(merged[1:], data)
					oddByte = nil
					data = merged
				}
				if len(data)%2 == 1 {
					oddByte = []byte{data[len(data)-1]}
					data = data[:len(data)-1]
				}
			}
			if len(data) > 0 {
				if werr := s.player.Write(data); werr != nil {
					return werr
				}
			}
		}
		if rerr != nil {
			if errors.Is(rerr, io.EOF) {
				return nil
			}
			if s.ctx.Err() != nil {
				return s.ctx.Err()
			}
			return rerr
		}
	}
	return nil
}

func (s *customStreamingTTS) drainLoop() {
	var firstErr error
	for job := range s.jobs {
		select {
		case <-job.ready:
		case <-s.ctx.Done():
			if job.resp != nil {
				job.resp.Body.Close()
				<-s.sem
			}
			if firstErr == nil {
				firstErr = s.ctx.Err()
			}
			continue
		}
		if job.err != nil {
			if firstErr == nil {
				firstErr = job.err
			}
			continue
		}
		if job.resp == nil {
			continue
		}
		if firstErr != nil {
			job.resp.Body.Close()
			<-s.sem
			continue
		}
		if err := s.streamBody(job.resp.Body); err != nil {
			firstErr = err
		}
	}
	s.done <- firstErr
}

func (s *customStreamingTTS) Finish(ctx context.Context) error {
	s.mu.Lock()
	if !s.closed {
		s.closed = true
		close(s.jobs)
	}
	s.mu.Unlock()
	select {
	case err := <-s.done:
		return err
	case <-ctx.Done():
		s.cancel()
		return ctx.Err()
	}
}

func (s *customStreamingTTS) Close() {
	s.cancel()
	s.mu.Lock()
	if !s.closed {
		s.closed = true
		close(s.jobs)
	}
	s.mu.Unlock()
}

func (m *assistantManager) monitorCustomLocalBargeIn(turnCtx context.Context, cancelTurn context.CancelFunc, cfg aiAssistantConfig, player audioOutput) <-chan bargeInResult {
	resCh := make(chan bargeInResult, 1)
	go func() {
		defer close(resCh)
		pcmCh, unsub := m.subscribePCM(false)
		defer unsub()
		startThresh, stopThresh := assistantVADThresholds(m.currentNoiseFloorDbfs(), cfg.BargeInSensitivity)
		bargeStart := min(-26.0, startThresh+4.0)
		bargeStop := stopThresh + 2.0

		for turnCtx.Err() == nil {
			speechRun := 0
			pre := make([][]byte, 0, 20)
			triggered := false
			for !triggered {
				select {
				case <-turnCtx.Done():
					return
				case frame := <-pcmCh:
					pre = append(pre, frame)
					if len(pre) > 20 {
						pre = pre[len(pre)-20:]
					}
					if frameRMSDbfs(frame) >= bargeStart {
						speechRun++
						if speechRun >= 18 {
							triggered = true
						}
					} else {
						speechRun = 0
					}
				}
			}

			player.SetDuck(true)
			var clip bytes.Buffer
			for _, f := range pre {
				clip.Write(f)
			}
			silenceRun := 0
			deadline := time.Now().Add(4 * time.Second)
			for turnCtx.Err() == nil && time.Now().Before(deadline) {
				select {
				case <-turnCtx.Done():
					return
				case frame := <-pcmCh:
					clip.Write(frame)
					if frameRMSDbfs(frame) >= bargeStop {
						silenceRun = 0
					} else {
						silenceRun++
						if silenceRun >= 34 {
							goto transcribe
						}
					}
				}
			}

		transcribe:
			if turnCtx.Err() != nil {
				return
			}
			asrCtx, cancelASR := context.WithTimeout(turnCtx, 5*time.Second)
			text, err := customTranscribeWAV(asrCtx, cfg.Custom, encodePCM16WAV(clip.Bytes(), 16000))
			cancelASR()
			if err != nil || strings.TrimSpace(text) == "" {
				player.SetDuck(false)
				continue
			}

			switch evaluateSemanticBargeIn(text, cfg.BackchannelWords) {
			case bargeInIgnore:
				player.SetDuck(false)
				continue
			case bargeInStop:
				m.incBargeIn()
				player.Abort()
				cancelTurn()
				resCh <- bargeInResult{StopSession: true}
				return
			case bargeInInterrupt, bargeInAmbiguous:
				m.incBargeIn()
				player.Abort()
				cancelTurn()
				m.setLiveUser(text)
				resCh <- bargeInResult{InterruptedText: text}
				return
			}
		}
	}()
	return resCh
}

func (m *assistantManager) executeCustomTurn(ctx context.Context, cfg aiAssistantConfig, userText string) (bargeInResult, error) {
	startedAt := time.Now()
	m.incTurn()
	m.setPhase("thinking")
	m.setLiveUser(userText)
	m.setLiveAssistant("")
	speaker, _ := m.currentSpeaker()
	m.appendHistory(aiChatMessage{
		Role:         "user",
		Provider:     assistantProviderCustom,
		Model:        cfg.Custom.ASRModel,
		Text:         userText,
		SpeakerName:  voicePrint.SpeakerLabelForMessage(speaker),
		SpeakerScore: speaker.Score,
	})

	turnCtx, cancelTurn := context.WithCancel(ctx)
	defer cancelTurn()

	player := newAudioPlayerFunc(customPlayerFormat(cfg.Custom))
	tts, err := newCustomStreamingTTS(turnCtx, cfg.Custom, player)
	if err != nil {
		player.Abort()
		return bargeInResult{}, err
	}
	defer tts.Close()

	var bargeCh <-chan bargeInResult
	m.tapMu.Lock()
	hasPCM := m.tapConnected
	m.tapMu.Unlock()
	if cfg.BargeInEnabled && hasPCM && strings.TrimSpace(cfg.Custom.ASRBaseURL) != "" {
		bargeCh = m.monitorCustomLocalBargeIn(turnCtx, cancelTurn, cfg, player)
	}

	messages := m.buildChatMessages(cfg.SystemPrompt, cfg.MaxHistoryTurns, "")
	chunker := &textSentenceChunker{}
	var speakingOnce sync.Once
	var assistantText string
	var latencyMs int64

	endpoint := resolveOpenAIEndpoint(cfg.Custom.LLMBaseURL, "/chat/completions")
	fullText, llmErr := streamOpenAIChatWithTools(turnCtx, assistantHTTPClient, endpoint, cfg.Custom.LLMAPIKey, cfg.Custom.LLMModel, messages, func(delta string) error {
		assistantText += delta
		m.setLiveAssistant(assistantText)
		for _, chunk := range chunker.Push(delta) {
			speakingOnce.Do(func() {
				latencyMs = time.Since(startedAt).Milliseconds()
				m.setPhase("speaking")
			})
			if serr := tts.SendText(turnCtx, chunk); serr != nil {
				return serr
			}
		}
		return nil
	})
	if errors.Is(llmErr, errAssistantSilentStop) {
		player.Abort()
		m.dropLastUserMessage()
		m.setLiveAssistant("")
		return bargeInResult{StopSession: true}, nil
	}
	if fullText != "" {
		assistantText = fullText
	}
	var ttsErr error
	if llmErr == nil {
		if tail := chunker.Flush(); tail != "" {
			speakingOnce.Do(func() {
				latencyMs = time.Since(startedAt).Milliseconds()
				m.setPhase("speaking")
			})
			_ = tts.SendText(turnCtx, tail)
		}
		ttsErr = tts.Finish(turnCtx)
		_ = player.Finish(turnCtx)
	} else {
		player.Abort()
	}

	var barge bargeInResult
	interrupted := false
	if bargeCh != nil {
		select {
		case b, ok := <-bargeCh:
			if ok {
				barge = b
				interrupted = b.StopSession || b.InterruptedText != ""
			}
		case <-time.After(150 * time.Millisecond):
		}
	}

	if strings.TrimSpace(assistantText) != "" {
		m.appendHistory(aiChatMessage{
			Role:        "assistant",
			Provider:    assistantProviderCustom,
			Model:       cfg.Custom.LLMModel,
			Text:        strings.TrimSpace(assistantText),
			Interrupted: interrupted,
			LatencyMs:   latencyMs,
		})
	}
	m.setLiveAssistant("")
	if interrupted {
		return barge, nil
	}
	if llmErr != nil && ctx.Err() == nil {
		return bargeInResult{}, llmErr
	}
	if ttsErr != nil && ctx.Err() == nil {
		return bargeInResult{}, ttsErr
	}
	return bargeInResult{}, nil
}

func (m *assistantManager) runCustomVoiceSession(ctx context.Context, cfg aiAssistantConfig) error {
	m.setConnected(true)
	timeout := time.Duration(cfg.ContinuousTimeoutSec) * time.Second
	pendingUser := ""
	idleDeadline := time.Now().Add(timeout)

	for ctx.Err() == nil {
		if pendingUser == "" {
			remaining := time.Until(idleDeadline)
			if remaining <= 0 {
				return nil
			}
			m.steerSessionBeam(-1)
			m.waitPlaybackTail(ctx)
			m.flushPreRoll()
			m.setPhase("listening")
			m.setLiveUser("")
			m.setLiveAssistant("")
			floor := m.currentNoiseFloorDbfs()
			pcmCh, unsub := m.subscribePCM(false)
			pcm, ok := recordUtterancePCM(ctx, pcmCh, floor, cfg.BargeInSensitivity, 8, 45, remaining, 15*time.Second)
			unsub()
			if !ok || len(pcm) == 0 {
				log.Printf("Custom voice listen ended without speech (noiseFloor=%.1f dBFS, wait=%v)", floor, remaining.Round(100*time.Millisecond))
				return nil
			}
			log.Printf("Custom voice captured %d bytes (%.2fs, noiseFloor=%.1f dBFS, peak=%.1f dBFS)",
				len(pcm), float64(len(pcm))/32000.0, floor, peakFrameRMSDbfs(pcm))
			m.setPhase("thinking")
			heard, err := customTranscribeWAV(ctx, cfg.Custom, encodePCM16WAV(pcm, 16000))
			if err != nil {
				return err
			}
			if strings.TrimSpace(heard) == "" {
				continue
			}
			pendingUser = strings.TrimSpace(heard)
		}

		barge, err := m.executeCustomTurn(ctx, cfg, pendingUser)
		if err != nil {
			return err
		}
		if barge.StopSession {
			return nil
		}
		pendingUser = barge.InterruptedText
		liveCfg := m.configCopy()
		if pendingUser == "" && !liveCfg.ContinuousEnabled {
			return nil
		}
		timeout = time.Duration(liveCfg.ContinuousTimeoutSec) * time.Second
		idleDeadline = time.Now().Add(timeout)
	}
	return nil
}
