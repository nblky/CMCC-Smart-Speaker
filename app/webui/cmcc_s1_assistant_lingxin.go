// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"context"
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
)

type lingxinSeqState struct {
	SN        string `json:"sn"`
	SessionID int64  `json:"sessionId"`
	RoundID   int64  `json:"roundId"`
}

func lingxinAuthHeaders(appID, appKey, sn string, now time.Time) http.Header {
	ts := strconv.FormatInt(now.UnixMilli(), 10)
	// Keys sorted strictly by ASCII order: app_id, sn, timestamp.
	paramString := url.QueryEscape("app_id") + "=" + url.QueryEscape(appID) +
		"&" + url.QueryEscape("sn") + "=" + url.QueryEscape(sn) +
		"&" + url.QueryEscape("timestamp") + "=" + url.QueryEscape(ts)

	mac := hmac.New(sha1.New, []byte(appKey))
	mac.Write([]byte(paramString))
	sig := base64.StdEncoding.EncodeToString(mac.Sum(nil))

	return http.Header{
		"app_id":    {appID},
		"sn":        {sn},
		"timestamp": {ts},
		"signature": {sig},
	}
}

func (m *assistantManager) nextLingxinTaskID(sn string, newSession bool) (string, int64, int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if newSession || m.lingxinSess <= 0 {
		m.lingxinSess++
		m.lingxinRnd = 1
	} else {
		m.lingxinRnd++
	}
	sess := m.lingxinSess
	rnd := m.lingxinRnd
	m.status.LingxinSessionSeq = sess
	m.status.LingxinRoundSeq = rnd
	raw, err := json.MarshalIndent(lingxinSeqState{
		SN:        sn,
		SessionID: sess,
		RoundID:   rnd,
	}, "", "  ")
	if err == nil {
		err = saveSetting(lingxinSeqFileName, append(raw, '\n'))
	}
	if err != nil {
		return "", sess, rnd, err
	}
	return fmt.Sprintf("%s^%d^%d", sn, sess, rnd), sess, rnd, nil
}

func (m *assistantManager) runLingxinVoiceSession(ctx context.Context, cfg aiAssistantConfig) error {
	m.lingxinConnMu.Lock()
	defer m.lingxinConnMu.Unlock()

	taskID, _, _, err := m.nextLingxinTaskID(cfg.Lingxin.SN, true)
	if err != nil {
		return fmt.Errorf("lingxin persist task_id: %w", err)
	}

	ws, _, err := websocket.Dial(ctx, cfg.Lingxin.WSURL, &websocket.DialOptions{
		HTTPHeader: lingxinAuthHeaders(cfg.Lingxin.AppID, cfg.Lingxin.AppKey, cfg.Lingxin.SN, time.Now()),
	})
	if err != nil {
		return fmt.Errorf("lingxin ws connect: %w", err)
	}
	ws.SetReadLimit(1 << 20)

	var writeMu sync.Mutex
	sendJSON := func(sendCtx context.Context, v any) error {
		raw, err := json.Marshal(v)
		if err != nil {
			return err
		}
		writeMu.Lock()
		defer writeMu.Unlock()
		return ws.Write(sendCtx, websocket.MessageText, raw)
	}

	payload := map[string]any{
		"task":        "chat_full_duplex",
		"ai_app_code": cfg.Lingxin.AIAppCode,
	}
	if cfg.Lingxin.FlowControlKB > 0 {
		payload["flow_control_parameters"] = map[string]any{
			"flow_control_strategy": "fixed_byte_rate",
			"max_size":              strconv.Itoa(cfg.Lingxin.FlowControlKB),
		}
	}
	if err := sendJSON(ctx, map[string]any{
		"header": map[string]any{
			"action":  "start_task",
			"task_id": taskID,
		},
		"payload": payload,
	}); err != nil {
		_ = ws.Close(websocket.StatusInternalError, "start_task")
		return err
	}

	if err := waitLingxinTaskStarted(ctx, ws); err != nil {
		_ = ws.Close(websocket.StatusInternalError, "task_started")
		return err
	}

	m.setConnected(true)
	m.setPhase("listening")
	m.setLiveUser("")
	m.setLiveAssistant("")

	var playerMu sync.Mutex
	var player audioOutput
	abortPlayer := func() {
		playerMu.Lock()
		p := player
		player = nil
		playerMu.Unlock()
		if p != nil {
			p.Abort()
		}
	}
	ensurePlayer := func() audioOutput {
		playerMu.Lock()
		defer playerMu.Unlock()
		if player == nil {
			player = newAudioPlayerFunc(cfg.Lingxin.AudioFormat)
		}
		return player
	}
	finishPlayer := func(fctx context.Context) {
		playerMu.Lock()
		p := player
		player = nil
		playerMu.Unlock()
		if p != nil {
			_ = p.Finish(fctx)
		}
	}

	defer func() {
		tCtx, tCancel := context.WithTimeout(context.Background(), time.Second)
		_ = sendJSON(tCtx, map[string]any{
			"header":  map[string]any{"action": "terminate_task", "task_id": taskID},
			"payload": map[string]any{},
		})
		tCancel()
		abortPlayer()
		_ = ws.Close(websocket.StatusNormalClosure, "session end")
	}()

	pcmCh, unsub := m.subscribePCM(true)
	defer unsub()

	sessCtx, cancelSess := context.WithCancel(ctx)
	defer cancelSess()

	sendErr := make(chan error, 1)
	go func() {
		var batch []byte
		for {
			select {
			case <-sessCtx.Done():
				return
			case frame := <-pcmCh:
				batch = append(batch, frame...)
				if len(batch) < pcmFrameBytes*2 {
					continue
				}
				writeMu.Lock()
				werr := ws.Write(sessCtx, websocket.MessageBinary, batch)
				writeMu.Unlock()
				batch = batch[:0]
				if werr != nil {
					if sessCtx.Err() == nil {
						sendErr <- werr
					}
					return
				}
			}
		}
	}()

	var pendingAssistant string
	var turnStart time.Time
	commitAssistant := func(interrupted bool) {
		if strings.TrimSpace(pendingAssistant) == "" {
			return
		}
		var lat int64
		if !turnStart.IsZero() {
			lat = time.Since(turnStart).Milliseconds()
		}
		m.appendHistory(aiChatMessage{
			Role:        "assistant",
			Provider:    assistantProviderLingxin,
			Model:       cfg.Lingxin.AIAppCode,
			Text:        strings.TrimSpace(pendingAssistant),
			Interrupted: interrupted,
			LatencyMs:   lat,
		})
		pendingAssistant = ""
		m.setLiveAssistant("")
	}

	for {
		select {
		case err := <-sendErr:
			return err
		default:
		}
		typ, data, err := ws.Read(sessCtx)
		if err != nil {
			commitAssistant(false)
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		if typ == websocket.MessageBinary {
			m.setPhase("speaking")
			if err := ensurePlayer().Write(data); err != nil {
				abortPlayer()
			}
			continue
		}

		var msg struct {
			Header struct {
				Action string `json:"action"`
				Code   string `json:"code"`
				ErrMsg string `json:"err_msg"`
			} `json:"header"`
			Payload struct {
				Text   string          `json:"text"`
				Type   string          `json:"type"`
				Result json.RawMessage `json:"result"`
			} `json:"payload"`
		}
		if json.Unmarshal(data, &msg) != nil {
			continue
		}
		if msg.Header.Code != "" && msg.Header.Code != "20000001" {
			return fmt.Errorf("lingxin %s (%s): %s", msg.Header.Action, msg.Header.Code, msg.Header.ErrMsg)
		}

		switch msg.Header.Action {
		case "asr_ended":
			txt := strings.TrimSpace(msg.Payload.Text)
			if txt != "" {
				m.incTurn()
				turnStart = time.Now()
				m.setPhase("thinking")
				m.setLiveUser(txt)
				pendingAssistant = ""
				m.setLiveAssistant("")
				m.appendHistory(aiChatMessage{
					Role:     "user",
					Provider: assistantProviderLingxin,
					Model:    cfg.Lingxin.AIAppCode,
					Text:     txt,
				})
			}
		case "text_output":
			switch msg.Payload.Type {
			case "agent_response_text":
				var s string
				if json.Unmarshal(msg.Payload.Result, &s) == nil && strings.TrimSpace(s) != "" {
					pendingAssistant = s
					m.setLiveAssistant(pendingAssistant)
				}
			case "llm_sentence_text":
				var s string
				if json.Unmarshal(msg.Payload.Result, &s) == nil && strings.TrimSpace(s) != "" {
					if !strings.Contains(pendingAssistant, s) {
						pendingAssistant += s
					}
					m.setLiveAssistant(pendingAssistant)
				}
			}
		case "task_interrupted":
			m.incBargeIn()
			abortPlayer()
			commitAssistant(true)
			m.setPhase("listening")
		case "task_ended":
			finishPlayer(sessCtx)
			commitAssistant(false)
			if msg.Payload.Type == "timeout" || msg.Payload.Type == "timout" {
				return nil
			}
			m.setPhase("listening")
		case "task_terminated":
			abortPlayer()
			commitAssistant(true)
			return nil
		}
	}
}

func waitLingxinTaskStarted(ctx context.Context, ws *websocket.Conn) error {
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
				Action string `json:"action"`
				Code   string `json:"code"`
				ErrMsg string `json:"err_msg"`
			} `json:"header"`
		}
		if json.Unmarshal(data, &msg) != nil {
			continue
		}
		if msg.Header.Action == "task_started" {
			if msg.Header.Code != "" && msg.Header.Code != "20000001" {
				return fmt.Errorf("lingxin start (%s): %s", msg.Header.Code, msg.Header.ErrMsg)
			}
			return nil
		}
	}
}
