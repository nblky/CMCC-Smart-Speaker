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
	"math"
	"mime/multipart"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
)

func deepseekTranscribeWAV(ctx context.Context, cfg aiAssistantConfig, wavBytes []byte) (string, error) {
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	if err := mw.WriteField("model", "deepseek/deepseek-asr"); err != nil {
		return "", err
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

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, cfg.DeepSeek.BaseURL+"/v1/tools/asr", &body)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+cfg.DeepSeek.APIKey)
	req.Header.Set("Content-Type", mw.FormDataContentType())

	resp, err := assistantHTTPClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("DeepSeek ASR HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var parsed struct {
		Text   string `json:"text"`
		Result string `json:"result"`
		Data   struct {
			Text string `json:"text"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return "", fmt.Errorf("DeepSeek ASR parse: %w", err)
	}
	for _, cand := range []string{parsed.Text, parsed.Data.Text, parsed.Result} {
		if t := strings.TrimSpace(cand); t != "" {
			return t, nil
		}
	}
	return "", nil
}

type deepseekTTSStream struct {
	ws      *websocket.Conn
	writeMu sync.Mutex
	done    chan error
}

func deepseekTTSWSURL(baseURL, voiceID string) (string, error) {
	u, err := url.Parse(baseURL)
	if err != nil {
		return "", err
	}
	switch u.Scheme {
	case "https":
		u.Scheme = "wss"
	case "http":
		u.Scheme = "ws"
	}
	u.Path = strings.TrimRight(u.Path, "/") + "/v1/tools/tts"
	q := u.Query()
	if voiceID == "" {
		voiceID = "stella"
	}
	q.Set("voice_id", voiceID)
	q.Set("format", "pcm")
	q.Set("filter_markdown", "true")
	u.RawQuery = q.Encode()
	return u.String(), nil
}

func dialDeepSeekTTS(ctx context.Context, cfg aiAssistantConfig, player audioOutput) (*deepseekTTSStream, error) {
	wsURL, err := deepseekTTSWSURL(cfg.DeepSeek.BaseURL, cfg.DeepSeek.TTSVoice)
	if err != nil {
		return nil, err
	}
	ws, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": {"Bearer " + cfg.DeepSeek.APIKey}},
	})
	if err != nil {
		return nil, fmt.Errorf("DeepSeek TTS connect: %w", err)
	}
	ws.SetReadLimit(1 << 20)

	s := &deepseekTTSStream{
		ws:   ws,
		done: make(chan error, 1),
	}
	go s.readLoop(ctx, player)
	return s, nil
}

func (s *deepseekTTSStream) readLoop(ctx context.Context, player audioOutput) {
	var retErr error
	defer func() {
		s.done <- retErr
	}()
	for {
		typ, data, err := s.ws.Read(ctx)
		if err != nil {
			var ce websocket.CloseError
			if errors.As(err, &ce) && (ce.Code == websocket.StatusNormalClosure || ce.Code == websocket.StatusGoingAway) {
				return
			}
			if errors.Is(err, io.EOF) {
				return
			}
			if ctx.Err() == nil {
				retErr = err
			}
			return
		}
		if typ == websocket.MessageBinary {
			if werr := player.Write(data); werr != nil {
				retErr = werr
				return
			}
		}
	}
}

func (s *deepseekTTSStream) SendText(ctx context.Context, text string) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	raw, _ := json.Marshal(map[string]string{"event": "text", "text": text})
	return s.ws.Write(ctx, websocket.MessageText, raw)
}

func (s *deepseekTTSStream) Finish(ctx context.Context) error {
	s.writeMu.Lock()
	raw, _ := json.Marshal(map[string]string{"event": "finish_text"})
	err := s.ws.Write(ctx, websocket.MessageText, raw)
	s.writeMu.Unlock()
	if err != nil {
		return err
	}
	select {
	case rerr := <-s.done:
		return rerr
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *deepseekTTSStream) Close() {
	_ = s.ws.Close(websocket.StatusNormalClosure, "close")
}

type streamingTTS interface {
	SendText(ctx context.Context, text string) error
	Finish(ctx context.Context) error
	Close()
}

// deepseekUsesBailianVoice enables Bailian ASR/TTS automatically whenever a
// Bailian API key is configured; otherwise DeepSeek's own ASR/TTS endpoints are used.
func deepseekUsesBailianVoice(cfg aiAssistantConfig) bool {
	return strings.TrimSpace(cfg.Bailian.APIKey) != ""
}

func recordUtterancePCM(ctx context.Context, pcmCh <-chan []byte, initialFloorDbfs float64, sensitivity string, minSpeechFrames, maxSilenceFrames int, maxWait, maxDur time.Duration) ([]byte, bool) {
	if maxWait <= 0 {
		return nil, false
	}
	waitTimer := time.NewTimer(maxWait)
	defer waitTimer.Stop()

	noiseFloor := initialFloorDbfs
	if noiseFloor == 0 {
		noiseFloor = -68.0
	}
	const minValidVoicedFrames = 12 // ~192 ms of real speech above startThresh

	framesSeen := 0
	preRoll := make([][]byte, 0, 25)
	speechRun := 0
	silenceRun := 0
	voicedFrames := 0
	voicedPowerSum := 0.0
	recording := false
	recStartThresh := -56.0
	var pcmBuf bytes.Buffer
	var durDeadline time.Time

	validateRecording := func() ([]byte, bool) {
		if voicedFrames < minValidVoicedFrames || pcmBuf.Len() == 0 {
			return nil, false
		}
		voicedRMS := 10.0 * math.Log10(max(voicedPowerSum/float64(voicedFrames), 1e-10))
		if voicedRMS < recStartThresh+1.0 {
			return nil, false
		}
		return append([]byte(nil), pcmBuf.Bytes()...), true
	}

	resetRecording := func() {
		recording = false
		speechRun = 0
		silenceRun = 0
		voicedFrames = 0
		voicedPowerSum = 0
		pcmBuf.Reset()
		preRoll = preRoll[:0]
	}

	for {
		select {
		case <-ctx.Done():
			return nil, false
		case <-waitTimer.C:
			if recording {
				if out, ok := validateRecording(); ok {
					return out, true
				}
			}
			return nil, false
		case frame := <-pcmCh:
			dbfs := frameRMSDbfs(frame)
			framesSeen++
			startThresh, stopThresh := assistantVADThresholds(noiseFloor, sensitivity)
			if !recording {
				if dbfs < startThresh-2.0 {
					alpha := 0.04
					if framesSeen <= 15 {
						alpha = 0.20
					}
					noiseFloor += alpha * (dbfs - noiseFloor)
					startThresh, stopThresh = assistantVADThresholds(noiseFloor, sensitivity)
				}
				preRoll = append(preRoll, frame)
				if len(preRoll) > 25 {
					preRoll = preRoll[len(preRoll)-25:]
				}
				if dbfs >= startThresh {
					speechRun++
					if speechRun >= minSpeechFrames {
						recording = true
						recStartThresh = startThresh
						durDeadline = time.Now().Add(maxDur)
						voicedFrames = 0
						voicedPowerSum = 0
						for _, f := range preRoll {
							pcmBuf.Write(f)
							fd := frameRMSDbfs(f)
							if fd >= startThresh {
								voicedFrames++
								voicedPowerSum += math.Pow(10.0, fd/10.0)
							}
						}
						silenceRun = 0
					}
				} else {
					speechRun = 0
				}
				continue
			}

			pcmBuf.Write(frame)
			if dbfs >= startThresh {
				voicedFrames++
				voicedPowerSum += math.Pow(10.0, dbfs/10.0)
			}
			if dbfs >= stopThresh {
				silenceRun = 0
			} else {
				silenceRun++
			}
			if silenceRun >= maxSilenceFrames || time.Now().After(durDeadline) {
				if out, ok := validateRecording(); ok {
					return out, true
				}
				// Transient ambient noise: silently discard and keep waiting on the same idle timer.
				resetRecording()
			}
		}
	}
}

func classifyAmbiguousDeepSeek(ctx context.Context, cfg aiAssistantConfig, text string) bool {
	jCtx, cancel := context.WithTimeout(ctx, 1800*time.Millisecond)
	defer cancel()
	msgs := []chatMsg{
		{
			Role:    "system",
			Content: "判断用户插话是否是想打断AI说话或发出新指令。如果是打断、否定、提问或停止命令，只回复 INTERRUPT；如果是附和（嗯、哦、对、继续等）或无意义噪声，只回复 IGNORE。",
		},
		{Role: "user", Content: text},
	}
	ans, err := streamOpenAIChat(jCtx, assistantHTTPClient, cfg.DeepSeek.BaseURL+"/chat/completions", cfg.DeepSeek.APIKey, cfg.DeepSeek.Model, msgs, nil)
	if err != nil {
		return false
	}
	return strings.Contains(strings.ToUpper(ans), "INTERRUPT")
}

func (m *assistantManager) monitorDeepSeekLocalBargeIn(turnCtx context.Context, cancelTurn context.CancelFunc, cfg aiAssistantConfig, player audioOutput) <-chan bargeInResult {
	resCh := make(chan bargeInResult, 1)
	go func() {
		defer close(resCh)
		pcmCh, unsub := m.subscribePCM(false)
		defer unsub()
		startThresh, stopThresh := assistantVADThresholds(m.currentNoiseFloorDbfs(), cfg.BargeInSensitivity)
		// Slightly higher threshold during TTS playback to avoid residual echo false triggers.
		bargeStart := min(-26.0, startThresh+4.0)
		bargeStop := stopThresh + 2.0

		for turnCtx.Err() == nil {
			// Wait for sustained speech (>= 280 ms) before soft-ducking playback.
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
			// Capture trailing barge-in phrase up to 550ms silence or 4s max.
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
			text, err := deepseekTranscribeWAV(asrCtx, cfg, encodePCM16WAV(clip.Bytes(), 16000))
			cancelASR()
			if err != nil || strings.TrimSpace(text) == "" {
				player.SetDuck(false)
				continue
			}

			decision := evaluateSemanticBargeIn(text, cfg.BackchannelWords)
			if decision == bargeInAmbiguous && cfg.DeepSeek.FastJudge {
				if classifyAmbiguousDeepSeek(turnCtx, cfg, text) {
					decision = bargeInInterrupt
				} else {
					decision = bargeInIgnore
				}
			}

			switch decision {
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

func (m *assistantManager) executeDeepSeekTurn(ctx context.Context, cfg aiAssistantConfig, userText string) (bargeInResult, error) {
	startedAt := time.Now()
	m.incTurn()
	m.setPhase("thinking")
	m.setLiveUser(userText)
	m.setLiveAssistant("")
	speaker, _ := m.currentSpeaker()
	m.appendHistory(aiChatMessage{
		Role:         "user",
		Provider:     assistantProviderDeepSeek,
		Model:        "deepseek-asr",
		Text:         userText,
		SpeakerName:  voicePrint.SpeakerLabelForMessage(speaker),
		SpeakerScore: speaker.Score,
	})

	turnCtx, cancelTurn := context.WithCancel(ctx)
	defer cancelTurn()

	player := newAudioPlayerFunc("pcm24k")
	var tts streamingTTS
	var err error
	if deepseekUsesBailianVoice(cfg) {
		tts, err = dialBailianTTS(turnCtx, cfg, player)
	} else {
		tts, err = dialDeepSeekTTS(turnCtx, cfg, player)
	}
	if err != nil {
		player.Abort()
		return bargeInResult{}, err
	}
	defer tts.Close()

	var bargeCh <-chan bargeInResult
	m.tapMu.Lock()
	hasPCM := m.tapConnected
	m.tapMu.Unlock()
	if cfg.BargeInEnabled && hasPCM {
		if deepseekUsesBailianVoice(cfg) {
			bargeCh = m.monitorStreamASRForBargeIn(turnCtx, cancelTurn, cfg, player)
		} else {
			bargeCh = m.monitorDeepSeekLocalBargeIn(turnCtx, cancelTurn, cfg, player)
		}
	}

	messages := m.buildChatMessages(cfg.SystemPrompt, cfg.MaxHistoryTurns, "")
	chunker := &textSentenceChunker{}
	var speakingOnce sync.Once
	var assistantText string
	var latencyMs int64

	endpoint := cfg.DeepSeek.BaseURL + "/chat/completions"
	fullText, llmErr := streamOpenAIChatWithTools(turnCtx, assistantHTTPClient, endpoint, cfg.DeepSeek.APIKey, cfg.DeepSeek.Model, messages, func(delta string) error {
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
	if llmErr == nil {
		if tail := chunker.Flush(); tail != "" {
			speakingOnce.Do(func() {
				latencyMs = time.Since(startedAt).Milliseconds()
				m.setPhase("speaking")
			})
			_ = tts.SendText(turnCtx, tail)
		}
		var ttsErr error
		if ferr := tts.Finish(turnCtx); ferr != nil {
			ttsErr = ferr
		}
		_ = player.Finish(turnCtx)
		if ttsErr != nil && turnCtx.Err() == nil {
			log.Printf("DeepSeek/Bailian TTS finish error: %v", ttsErr)
		}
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
			Provider:    assistantProviderDeepSeek,
			Model:       cfg.DeepSeek.Model,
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
	return bargeInResult{}, nil
}

func (m *assistantManager) runDeepSeekVoiceSession(ctx context.Context, cfg aiAssistantConfig) error {
	m.setConnected(true)
	timeout := time.Duration(cfg.ContinuousTimeoutSec) * time.Second
	pendingUser := ""
	useBailianVoice := deepseekUsesBailianVoice(cfg)

	idleDeadline := time.Now().Add(timeout)
	for ctx.Err() == nil {
		if pendingUser == "" {
			remaining := time.Until(idleDeadline)
			if remaining <= 0 {
				return nil
			}
			if useBailianVoice {
				heard, _, err := m.listenBailianUtterance(ctx, cfg, remaining)
				if err != nil {
					return err
				}
				if heard == "" {
					return nil
				}
				pendingUser = heard
			} else {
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
					log.Printf("DeepSeek voice listen ended without speech (noiseFloor=%.1f dBFS, wait=%v)", floor, remaining.Round(100*time.Millisecond))
					return nil
				}
				log.Printf("DeepSeek voice captured %d bytes (%.2fs, noiseFloor=%.1f dBFS, peak=%.1f dBFS)",
					len(pcm), float64(len(pcm))/32000.0, floor, peakFrameRMSDbfs(pcm))
				m.setPhase("thinking")
				heard, err := deepseekTranscribeWAV(ctx, cfg, encodePCM16WAV(pcm, 16000))
				if err != nil {
					return err
				}
				if strings.TrimSpace(heard) == "" {
					continue
				}
				pendingUser = strings.TrimSpace(heard)
			}
		}

		barge, err := m.executeDeepSeekTurn(ctx, cfg, pendingUser)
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
