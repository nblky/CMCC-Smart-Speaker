// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
)

type asrEvent struct {
	Text        string
	SentenceEnd bool
	Err         error
}

type bargeInResult struct {
	StopSession     bool
	InterruptedText string
}

type bailianASRClient struct {
	ws      *websocket.Conn
	taskID  string
	writeMu sync.Mutex
	events  chan asrEvent
	done    chan struct{}
}

func bailianWSHeaders(apiKey, workspaceID string) http.Header {
	h := http.Header{
		"Authorization": {"Bearer " + apiKey},
	}
	if strings.TrimSpace(workspaceID) != "" {
		h.Set("X-DashScope-WorkSpace", strings.TrimSpace(workspaceID))
	}
	return h
}

func dialBailianASR(ctx context.Context, cfg aiAssistantConfig) (*bailianASRClient, error) {
	ws, _, err := websocket.Dial(ctx, cfg.Bailian.WSURL, &websocket.DialOptions{
		HTTPHeader: bailianWSHeaders(cfg.Bailian.APIKey, cfg.Bailian.WorkspaceID),
	})
	if err != nil {
		return nil, fmt.Errorf("bailian asr connect: %w", err)
	}
	ws.SetReadLimit(1 << 20)

	taskID := newUUID()
	startMsg := map[string]any{
		"header": map[string]any{
			"action":    "run-task",
			"task_id":   taskID,
			"streaming": "duplex",
		},
		"payload": map[string]any{
			"task_group": "audio",
			"task":       "asr",
			"function":   "recognition",
			"model":      cfg.Bailian.ASRModel,
			"parameters": map[string]any{
				"format":                       "pcm",
				"sample_rate":                  16000,
				"enable_punctuation_prediction": true,
				"enable_itn":                   true,
			},
			"input": map[string]any{},
		},
	}
	raw, _ := json.Marshal(startMsg)
	if err := ws.Write(ctx, websocket.MessageText, raw); err != nil {
		ws.Close(websocket.StatusInternalError, "write run-task")
		return nil, err
	}

	if err := waitDashScopeTaskStarted(ctx, ws); err != nil {
		ws.Close(websocket.StatusInternalError, "task-started")
		return nil, fmt.Errorf("bailian asr start: %w", err)
	}

	c := &bailianASRClient{
		ws:     ws,
		taskID: taskID,
		events: make(chan asrEvent, 32),
		done:   make(chan struct{}),
	}
	go c.readLoop(ctx)
	return c, nil
}

func waitDashScopeTaskStarted(ctx context.Context, ws *websocket.Conn) error {
	waitCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	for {
		typ, data, err := ws.Read(waitCtx)
		if err != nil {
			return err
		}
		if typ != websocket.MessageText {
			continue
		}
		var msg struct {
			Header struct {
				Event        string `json:"event"`
				ErrorCode    string `json:"error_code"`
				ErrorMessage string `json:"error_message"`
			} `json:"header"`
		}
		if json.Unmarshal(data, &msg) != nil {
			continue
		}
		switch msg.Header.Event {
		case "task-started":
			return nil
		case "task-failed":
			return fmt.Errorf("%s: %s", msg.Header.ErrorCode, msg.Header.ErrorMessage)
		}
	}
}

func (c *bailianASRClient) readLoop(ctx context.Context) {
	defer close(c.done)
	defer close(c.events)
	for {
		typ, data, err := c.ws.Read(ctx)
		if err != nil {
			if ctx.Err() == nil {
				c.events <- asrEvent{Err: err}
			}
			return
		}
		if typ != websocket.MessageText {
			continue
		}
		var msg struct {
			Header struct {
				Event        string `json:"event"`
				ErrorCode    string `json:"error_code"`
				ErrorMessage string `json:"error_message"`
			} `json:"header"`
			Payload struct {
				Output struct {
					Sentence struct {
						Text        string `json:"text"`
						SentenceEnd bool   `json:"sentence_end"`
						Heartbeat   bool   `json:"heartbeat"`
					} `json:"sentence"`
				} `json:"output"`
			} `json:"payload"`
		}
		if json.Unmarshal(data, &msg) != nil {
			continue
		}
		switch msg.Header.Event {
		case "result-generated":
			s := msg.Payload.Output.Sentence
			if s.Heartbeat {
				continue
			}
			c.events <- asrEvent{Text: s.Text, SentenceEnd: s.SentenceEnd}
		case "task-finished":
			return
		case "task-failed":
			c.events <- asrEvent{Err: fmt.Errorf("asr task-failed %s: %s", msg.Header.ErrorCode, msg.Header.ErrorMessage)}
			return
		}
	}
}

func (c *bailianASRClient) SendPCM(ctx context.Context, pcm []byte) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	return c.ws.Write(ctx, websocket.MessageBinary, pcm)
}

func (c *bailianASRClient) Finish() error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	raw, _ := json.Marshal(map[string]any{
		"header":  map[string]any{"action": "finish-task", "task_id": c.taskID},
		"payload": map[string]any{},
	})
	fCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	return c.ws.Write(fCtx, websocket.MessageText, raw)
}

func (c *bailianASRClient) Close() {
	_ = c.ws.Close(websocket.StatusNormalClosure, "done")
}

type bailianTTSStream struct {
	ws      *websocket.Conn
	taskID  string
	writeMu sync.Mutex
	done    chan error
}

func dialBailianTTS(ctx context.Context, cfg aiAssistantConfig, player audioOutput) (*bailianTTSStream, error) {
	ws, _, err := websocket.Dial(ctx, cfg.Bailian.WSURL, &websocket.DialOptions{
		HTTPHeader: bailianWSHeaders(cfg.Bailian.APIKey, cfg.Bailian.WorkspaceID),
	})
	if err != nil {
		return nil, fmt.Errorf("bailian tts connect: %w", err)
	}
	ws.SetReadLimit(1 << 20)

	taskID := newUUID()
	startMsg := map[string]any{
		"header": map[string]any{
			"action":    "run-task",
			"task_id":   taskID,
			"streaming": "duplex",
		},
		"payload": map[string]any{
			"task_group": "audio",
			"task":       "tts",
			"function":   "SpeechSynthesizer",
			"model":      cfg.Bailian.TTSModel,
			"parameters": map[string]any{
				"text_type":   "PlainText",
				"voice":       cfg.Bailian.TTSVoice,
				"format":      "pcm",
				"sample_rate": 24000,
				"volume":      50,
				"speech_rate": 1.0,
			},
			"input": map[string]any{},
		},
	}
	raw, _ := json.Marshal(startMsg)
	if err := ws.Write(ctx, websocket.MessageText, raw); err != nil {
		ws.Close(websocket.StatusInternalError, "write run-task")
		return nil, err
	}
	if err := waitDashScopeTaskStarted(ctx, ws); err != nil {
		ws.Close(websocket.StatusInternalError, "task-started")
		return nil, fmt.Errorf("bailian tts start: %w", err)
	}

	s := &bailianTTSStream{
		ws:     ws,
		taskID: taskID,
		done:   make(chan error, 1),
	}
	go s.readLoop(ctx, player)
	return s, nil
}

func (s *bailianTTSStream) readLoop(ctx context.Context, player audioOutput) {
	var retErr error
	defer func() {
		s.done <- retErr
	}()
	for {
		typ, data, err := s.ws.Read(ctx)
		if err != nil {
			if ctx.Err() == nil && retErr == nil {
				retErr = err
			}
			return
		}
		if typ == websocket.MessageBinary {
			if werr := player.Write(data); werr != nil {
				retErr = werr
				return
			}
			continue
		}
		var msg struct {
			Header struct {
				Event        string `json:"event"`
				ErrorCode    string `json:"error_code"`
				ErrorMessage string `json:"error_message"`
			} `json:"header"`
		}
		if json.Unmarshal(data, &msg) != nil {
			continue
		}
		switch msg.Header.Event {
		case "task-finished":
			return
		case "task-failed":
			retErr = fmt.Errorf("tts task-failed %s: %s", msg.Header.ErrorCode, msg.Header.ErrorMessage)
			return
		}
	}
}

func (s *bailianTTSStream) SendText(ctx context.Context, text string) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	raw, _ := json.Marshal(map[string]any{
		"header": map[string]any{"action": "continue-task", "task_id": s.taskID},
		"payload": map[string]any{
			"input": map[string]any{"text": text},
		},
	})
	return s.ws.Write(ctx, websocket.MessageText, raw)
}

func (s *bailianTTSStream) Finish(ctx context.Context) error {
	s.writeMu.Lock()
	raw, _ := json.Marshal(map[string]any{
		"header":  map[string]any{"action": "finish-task", "task_id": s.taskID},
		"payload": map[string]any{},
	})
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

func (s *bailianTTSStream) Close() {
	_ = s.ws.Close(websocket.StatusNormalClosure, "close")
}

func (m *assistantManager) listenBailianUtterance(ctx context.Context, cfg aiAssistantConfig, timeout time.Duration) (string, error) {
	m.setPhase("listening")
	m.setLiveUser("")
	m.setLiveAssistant("")

	asr, err := dialBailianASR(ctx, cfg)
	if err != nil {
		return "", err
	}
	defer func() {
		_ = asr.Finish()
		asr.Close()
	}()

	pcmCh, unsub := m.subscribePCM(true)
	defer unsub()

	sendErr := make(chan error, 1)
	pumpCtx, stopPump := context.WithCancel(ctx)
	defer stopPump()
	go func() {
		for {
			select {
			case <-pumpCtx.Done():
				return
			case frame := <-pcmCh:
				if err := asr.SendPCM(pumpCtx, frame); err != nil {
					if pumpCtx.Err() == nil {
						sendErr <- err
					}
					return
				}
			}
		}
	}()

	idleTimer := time.NewTimer(timeout)
	defer idleTimer.Stop()
	var partial string
	var partialTimer *time.Timer
	var partialC <-chan time.Time

	for {
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case err := <-sendErr:
			return "", err
		case <-idleTimer.C:
			if strings.TrimSpace(partial) != "" {
				return strings.TrimSpace(partial), nil
			}
			return "", nil
		case <-partialC:
			if strings.TrimSpace(partial) != "" {
				return strings.TrimSpace(partial), nil
			}
			return "", nil
		case evt, ok := <-asr.events:
			if !ok {
				return strings.TrimSpace(partial), nil
			}
			if evt.Err != nil {
				return "", evt.Err
			}
			text := strings.TrimSpace(evt.Text)
			if text == "" {
				continue
			}
			partial = text
			m.setLiveUser(text)
			if !idleTimer.Stop() {
				select {
				case <-idleTimer.C:
				default:
				}
			}
			idleTimer.Reset(timeout)

			if evt.SentenceEnd {
				return text, nil
			}
			if partialTimer == nil {
				partialTimer = time.NewTimer(1300 * time.Millisecond)
				partialC = partialTimer.C
			} else {
				if !partialTimer.Stop() {
					select {
					case <-partialTimer.C:
					default:
					}
				}
				partialTimer.Reset(1300 * time.Millisecond)
			}
		}
	}
}

func (m *assistantManager) monitorStreamASRForBargeIn(turnCtx context.Context, cancelTurn context.CancelFunc, cfg aiAssistantConfig, player audioOutput) <-chan bargeInResult {
	resCh := make(chan bargeInResult, 1)
	go func() {
		defer close(resCh)
		asr, err := dialBailianASR(turnCtx, cfg)
		if err != nil {
			return
		}
		defer func() {
			_ = asr.Finish()
			asr.Close()
		}()

		pcmCh, unsub := m.subscribePCM(false)
		defer unsub()

		go func() {
			for {
				select {
				case <-turnCtx.Done():
					return
				case frame := <-pcmCh:
					if err := asr.SendPCM(turnCtx, frame); err != nil {
						return
					}
				}
			}
		}()

		for {
			select {
			case <-turnCtx.Done():
				return
			case evt, ok := <-asr.events:
				if !ok || evt.Err != nil {
					return
				}
				decision := evaluateSemanticBargeIn(evt.Text, cfg.BackchannelWords)
				switch decision {
				case bargeInIgnore:
					continue
				case bargeInStop:
					m.incBargeIn()
					player.Abort()
					cancelTurn()
					resCh <- bargeInResult{StopSession: true}
					return
				case bargeInInterrupt:
					m.incBargeIn()
					player.Abort()
					cancelTurn()
					text := strings.TrimSpace(evt.Text)
					m.setLiveUser(text)
					if !evt.SentenceEnd {
						text = collectBailianRemainder(asr, pcmCh, text)
					}
					resCh <- bargeInResult{InterruptedText: text}
					return
				case bargeInAmbiguous:
					continue
				}
			}
		}
	}()
	return resCh
}

func collectBailianRemainder(asr *bailianASRClient, pcmCh <-chan []byte, initial string) string {
	collectCtx, cancel := context.WithTimeout(context.Background(), 2500*time.Millisecond)
	defer cancel()

	go func() {
		for {
			select {
			case <-collectCtx.Done():
				return
			case frame := <-pcmCh:
				if err := asr.SendPCM(collectCtx, frame); err != nil {
					return
				}
			}
		}
	}()

	best := initial
	quietTimer := time.NewTimer(800 * time.Millisecond)
	defer quietTimer.Stop()
	for {
		select {
		case <-collectCtx.Done():
			return best
		case <-quietTimer.C:
			return best
		case evt, ok := <-asr.events:
			if !ok || evt.Err != nil {
				return best
			}
			if t := strings.TrimSpace(evt.Text); t != "" {
				best = t
				if !quietTimer.Stop() {
					select {
					case <-quietTimer.C:
					default:
					}
				}
				quietTimer.Reset(650 * time.Millisecond)
			}
			if evt.SentenceEnd {
				return best
			}
		}
	}
}

func (m *assistantManager) executeBailianTurn(ctx context.Context, cfg aiAssistantConfig, userText string) (bargeInResult, error) {
	startedAt := time.Now()
	m.incTurn()
	m.setPhase("thinking")
	m.setLiveUser(userText)
	m.setLiveAssistant("")
	m.appendHistory(aiChatMessage{
		Role:     "user",
		Provider: assistantProviderBailian,
		Model:    cfg.Bailian.ASRModel,
		Text:     userText,
	})

	turnCtx, cancelTurn := context.WithCancel(ctx)
	defer cancelTurn()

	player := newAudioPlayerFunc("pcm24k")
	tts, err := dialBailianTTS(turnCtx, cfg, player)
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
		bargeCh = m.monitorStreamASRForBargeIn(turnCtx, cancelTurn, cfg, player)
	}

	messages := m.buildChatMessages(cfg.SystemPrompt, cfg.MaxHistoryTurns, "")
	chunker := &textSentenceChunker{}
	var speakingOnce sync.Once
	var assistantText string
	var latencyMs int64

	endpoint := cfg.Bailian.BaseURL + "/chat/completions"
	fullText, llmErr := streamOpenAIChat(turnCtx, assistantHTTPClient, endpoint, cfg.Bailian.APIKey, cfg.Bailian.Model, messages, func(delta string) error {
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
			Provider:    assistantProviderBailian,
			Model:       cfg.Bailian.Model,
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

func (m *assistantManager) runBailianVoiceSession(ctx context.Context, cfg aiAssistantConfig) error {
	m.setConnected(true)
	timeout := time.Duration(cfg.ContinuousTimeoutSec) * time.Second
	pendingUser := ""

	for ctx.Err() == nil {
		if pendingUser == "" {
			heard, err := m.listenBailianUtterance(ctx, cfg, timeout)
			if err != nil {
				return err
			}
			if heard == "" {
				return nil
			}
			pendingUser = heard
		}
		barge, err := m.executeBailianTurn(ctx, cfg, pendingUser)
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
