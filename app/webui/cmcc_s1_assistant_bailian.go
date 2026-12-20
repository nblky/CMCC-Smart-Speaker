// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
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
		"header":  map[string]any{"action": "finish-task", "task_id": c.taskID, "streaming": "duplex"},
		"payload": map[string]any{"input": map[string]any{}},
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
				"rate":        1.0,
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
		"header": map[string]any{"action": "continue-task", "task_id": s.taskID, "streaming": "duplex"},
		"payload": map[string]any{
			"input": map[string]any{"text": text},
		},
	})
	return s.ws.Write(ctx, websocket.MessageText, raw)
}

func (s *bailianTTSStream) Finish(ctx context.Context) error {
	s.writeMu.Lock()
	raw, _ := json.Marshal(map[string]any{
		"header":  map[string]any{"action": "finish-task", "task_id": s.taskID, "streaming": "duplex"},
		"payload": map[string]any{"input": map[string]any{}},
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

func (m *assistantManager) listenBailianUtterance(ctx context.Context, cfg aiAssistantConfig, timeout time.Duration) (string, []byte, error) {
	m.setPhase("listening")
	m.setLiveUser("")
	m.setLiveAssistant("")

	asr, err := dialBailianASR(ctx, cfg)
	if err != nil {
		return "", nil, err
	}
	defer func() {
		_ = asr.Finish()
		asr.Close()
	}()

	m.steerSessionBeam(-1)
	pcmCh, unsub := m.subscribePCM(false)
	defer unsub()

	sendErr := make(chan error, 1)
	pumpCtx, stopPump := context.WithCancel(ctx)
	defer stopPump()
	var pcmMu sync.Mutex
	var pcmBuf bytes.Buffer
	const maxVoiceprintPCM = 16000 * 8 * 2
	go func() {
		for {
			select {
			case <-pumpCtx.Done():
				return
			case frame := <-pcmCh:
				if m.isPlaybackWindow(time.Now()) {
					continue
				}
				pcmMu.Lock()
				if pcmBuf.Len() < maxVoiceprintPCM {
					pcmBuf.Write(frame)
				}
				pcmMu.Unlock()
				if err := asr.SendPCM(pumpCtx, frame); err != nil {
					if pumpCtx.Err() == nil {
						sendErr <- err
					}
					return
				}
			}
		}
	}()
	takePCM := func() []byte {
		pcmMu.Lock()
		defer pcmMu.Unlock()
		return bytes.Clone(pcmBuf.Bytes())
	}

	idleTimer := time.NewTimer(timeout)
	defer idleTimer.Stop()
	var partial string
	var partialTimer *time.Timer
	var partialC <-chan time.Time

	for {
		select {
		case <-ctx.Done():
			return "", nil, ctx.Err()
		case err := <-sendErr:
			return "", nil, err
		case <-idleTimer.C:
			if strings.TrimSpace(partial) != "" {
				return strings.TrimSpace(partial), takePCM(), nil
			}
			return "", nil, nil
		case <-partialC:
			if strings.TrimSpace(partial) != "" {
				return strings.TrimSpace(partial), takePCM(), nil
			}
			return "", nil, nil
		case evt, ok := <-asr.events:
			if !ok {
				return strings.TrimSpace(partial), takePCM(), nil
			}
			if evt.Err != nil {
				return "", nil, evt.Err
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
				return text, takePCM(), nil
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

const (
	bailianBargePreRollCap = 15 // ~240ms at 16ms/frame
	bailianBargeQuietClose = 25 // ~400ms quiet closes gate and unducks
)

func bailianBargeGateThresholds(sensitivity string, noiseFloorDbfs float64, speechSock bool) (startDbfs, stopDbfs float64, minFrames int) {
	switch sensitivity {
	case "high":
		startDbfs = -36.0
	case "low":
		startDbfs = -28.0
	default:
		startDbfs = -32.0
	}
	if !speechSock {
		startDbfs += 6.0
	}
	adaptive := noiseFloorDbfs + 15.0
	if adaptive > startDbfs {
		startDbfs = adaptive
	}
	if startDbfs > -20.0 {
		startDbfs = -20.0
	}
	return startDbfs, startDbfs - 5.0, 6 // ~96ms sustained double-talk
}

// bailianBargeGate keeps sub-threshold post-AEC3 residual echo out of
// DashScope fun-asr-realtime during TTS playback, sending comfort-silence
// frames to keep the WebSocket alive until real near-field speech appears.
type bailianBargeGate struct {
	open     bool
	loudRun  int
	quietRun int
	preRoll  [][]byte
	zeroBuf  []byte
}

func newBailianBargeGate() *bailianBargeGate {
	return &bailianBargeGate{
		preRoll: make([][]byte, 0, bailianBargePreRollCap),
		zeroBuf: make([]byte, pcmFrameBytes),
	}
}

func (g *bailianBargeGate) silenceFor(n int) []byte {
	if n <= len(g.zeroBuf) {
		return g.zeroBuf[:n]
	}
	return make([]byte, n)
}

func (g *bailianBargeGate) ProcessFrame(frame []byte, sensitivity string, noiseFloorDbfs float64, speechSock bool) (frames [][]byte, duckCmd int) {
	startThresh, stopThresh, minFrames := bailianBargeGateThresholds(sensitivity, noiseFloorDbfs, speechSock)
	dbfs := frameRMSDbfs(frame)

	if g.open {
		if dbfs >= stopThresh {
			g.quietRun = 0
		} else {
			g.quietRun++
			if g.quietRun >= bailianBargeQuietClose {
				g.open = false
				g.loudRun = 0
				g.quietRun = 0
				g.preRoll = g.preRoll[:0]
				return [][]byte{g.silenceFor(len(frame))}, -1
			}
		}
		return [][]byte{frame}, 0
	}

	g.preRoll = append(g.preRoll, frame)
	if len(g.preRoll) > bailianBargePreRollCap {
		g.preRoll = g.preRoll[len(g.preRoll)-bailianBargePreRollCap:]
	}
	if dbfs >= startThresh {
		g.loudRun++
		if g.loudRun >= minFrames {
			g.open = true
			g.loudRun = 0
			g.quietRun = 0
			out := make([][]byte, len(g.preRoll))
			copy(out, g.preRoll)
			g.preRoll = g.preRoll[:0]
			return out, 1
		}
	} else {
		g.loudRun = 0
	}
	return [][]byte{g.silenceFor(len(frame))}, 0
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

		gate := newBailianBargeGate()
		go func() {
			for {
				select {
				case <-turnCtx.Done():
					return
				case frame := <-pcmCh:
					outFrames, duckCmd := gate.ProcessFrame(
						frame,
						cfg.BargeInSensitivity,
						m.currentNoiseFloorDbfs(),
						m.isUsingSpeechSock(),
					)
					if duckCmd > 0 {
						player.SetDuck(true)
					} else if duckCmd < 0 {
						player.SetDuck(false)
					}
					for _, out := range outFrames {
						if err := asr.SendPCM(turnCtx, out); err != nil {
							return
						}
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
	speaker, _ := m.currentSpeaker()
	m.appendHistory(aiChatMessage{
		Role:         "user",
		Provider:     assistantProviderBailian,
		Model:        cfg.Bailian.ASRModel,
		Text:         userText,
		SpeakerName:  voicePrint.SpeakerLabelForMessage(speaker),
		SpeakerScore: speaker.Score,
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
	fullText, llmErr := streamOpenAIChatWithTools(turnCtx, assistantHTTPClient, endpoint, cfg.Bailian.APIKey, cfg.Bailian.Model, messages, func(delta string) error {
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
			if serr := tts.SendText(turnCtx, tail); serr != nil && ttsErr == nil {
				ttsErr = serr
			}
		}
		if ferr := tts.Finish(turnCtx); ferr != nil && ttsErr == nil {
			ttsErr = ferr
		}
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
	if ttsErr != nil && ctx.Err() == nil {
		log.Printf("Bailian TTS error: %v", ttsErr)
		return bargeInResult{}, fmt.Errorf("bailian tts: %w", ttsErr)
	}
	return bargeInResult{}, nil
}

func (m *assistantManager) runBailianVoiceSession(ctx context.Context, cfg aiAssistantConfig) error {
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
			heard, _, err := m.listenBailianUtterance(ctx, cfg, remaining)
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
		liveCfg := m.configCopy()
		if pendingUser == "" && !liveCfg.ContinuousEnabled {
			return nil
		}
		timeout = time.Duration(liveCfg.ContinuousTimeoutSec) * time.Second
		idleDeadline = time.Now().Add(timeout)
	}
	return nil
}
