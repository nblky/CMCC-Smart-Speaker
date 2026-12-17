// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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

func recordUtterancePCM(ctx context.Context, pcmCh <-chan []byte, threshDbfs float64, minSpeechFrames, maxSilenceFrames int, maxWait, maxDur time.Duration) ([]byte, bool) {
	waitTimer := time.NewTimer(maxWait)
	defer waitTimer.Stop()

	preRoll := make([][]byte, 0, 20)
	speechRun := 0
	silenceRun := 0
	recording := false
	var pcmBuf bytes.Buffer
	var durDeadline time.Time

	for {
		select {
		case <-ctx.Done():
			return nil, false
		case <-waitTimer.C:
			if recording && pcmBuf.Len() > 0 {
				return pcmBuf.Bytes(), true
			}
			return nil, false
		case frame := <-pcmCh:
			dbfs := frameRMSDbfs(frame)
			isSpeech := dbfs >= threshDbfs
			if !recording {
				preRoll = append(preRoll, frame)
				if len(preRoll) > 20 {
					preRoll = preRoll[len(preRoll)-20:]
				}
				if isSpeech {
					speechRun++
					if speechRun >= minSpeechFrames {
						recording = true
						durDeadline = time.Now().Add(maxDur)
						for _, f := range preRoll {
							pcmBuf.Write(f)
						}
						silenceRun = 0
					}
				} else {
					speechRun = 0
				}
				continue
			}

			pcmBuf.Write(frame)
			if isSpeech {
				silenceRun = 0
			} else {
				silenceRun++
			}
			if silenceRun >= maxSilenceFrames || time.Now().After(durDeadline) {
				return pcmBuf.Bytes(), true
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
		thresh := vadThresholdDbfs(cfg.BargeInSensitivity)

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
					if frameRMSDbfs(frame) >= thresh {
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
					if frameRMSDbfs(frame) >= thresh {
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
	m.appendHistory(aiChatMessage{
		Role:     "user",
		Provider: assistantProviderDeepSeek,
		Model:    "deepseek-asr",
		Text:     userText,
	})

	turnCtx, cancelTurn := context.WithCancel(ctx)
	defer cancelTurn()

	player := newAudioPlayerFunc("pcm24k")
	tts, err := dialDeepSeekTTS(turnCtx, cfg, player)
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
		if cfg.DeepSeek.UseBailianASR && cfg.Bailian.APIKey != "" {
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
	fullText, llmErr := streamOpenAIChat(turnCtx, assistantHTTPClient, endpoint, cfg.DeepSeek.APIKey, cfg.DeepSeek.Model, messages, func(delta string) error {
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
		_ = tts.Finish(turnCtx)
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
	thresh := vadThresholdDbfs(cfg.BargeInSensitivity)

	for ctx.Err() == nil {
		if pendingUser == "" {
			if cfg.DeepSeek.UseBailianASR && cfg.Bailian.APIKey != "" {
				heard, err := m.listenBailianUtterance(ctx, cfg, timeout)
				if err != nil {
					return err
				}
				if heard == "" {
					return nil
				}
				pendingUser = heard
			} else {
				m.setPhase("listening")
				m.setLiveUser("")
				m.setLiveAssistant("")
				pcmCh, unsub := m.subscribePCM(true)
				pcm, ok := recordUtterancePCM(ctx, pcmCh, thresh, 10, 45, timeout, 15*time.Second)
				unsub()
				if !ok || len(pcm) == 0 {
					return nil
				}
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
	}
	return nil
}
