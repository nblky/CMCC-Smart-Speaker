// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"time"
)

type chatToolCallFunc struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

type chatToolCall struct {
	ID       string           `json:"id"`
	Type     string           `json:"type"`
	Function chatToolCallFunc `json:"function"`
}

var (
	assistantToolExecutor  = executeAssistantToolCallDefault
	errAssistantSilentStop = errors.New("assistant conversation ended silently")
)

func assistantDeviceTools() []map[string]any {
	return []map[string]any{
		{
			"type": "function",
			"function": map[string]any{
				"name":        "control_volume",
				"description": "调整或查询智能音箱当前系统音量，支持设置百分比、调大、调小、静音或取消静音。",
				"parameters": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"action": map[string]any{
							"type":        "string",
							"enum":        []string{"set", "up", "down", "mute", "unmute", "get"},
							"description": "音量操作类型：set=设为指定百分比，up=调大，down=调小，mute=静音，unmute=取消静音，get=查询当前音量。",
						},
						"percent": map[string]any{
							"type":        "integer",
							"minimum":     0,
							"maximum":     100,
							"description": "当 action=set 时必填，目标音量百分比（0 到 100）。",
						},
						"steps": map[string]any{
							"type":        "integer",
							"minimum":     1,
							"maximum":     5,
							"description": "当 action=up 或 down 时可选，步进档数，默认为 1。",
						},
					},
					"required": []string{"action"},
				},
			},
		},
		{
			"type": "function",
			"function": map[string]any{
				"name":        "manage_alarm",
				"description": "管理音箱本地闹钟和倒计时，支持新增闹钟、删除闹钟、设置倒计时、取消倒计时、停止响铃和查询闹钟列表。",
				"parameters": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"action": map[string]any{
							"type":        "string",
							"enum":        []string{"add_alarm", "delete_alarm", "set_timer", "cancel_timer", "stop_ringing", "list"},
							"description": "闹钟/倒计时操作类型。",
						},
						"at": map[string]any{
							"type":        "string",
							"description": "24 小时制时间 HH:MM（如 07:30、19:00），当 action=add_alarm 或 delete_alarm 时必填。",
						},
						"repeat": map[string]any{
							"type":        "string",
							"enum":        []string{"once", "daily", "weekdays", "weekend"},
							"description": "重复周期：once=仅一次，daily=每天，weekdays=工作日，weekend=周末。默认 once。",
						},
						"seconds": map[string]any{
							"type":        "integer",
							"minimum":     1,
							"maximum":     86400,
							"description": "倒计时秒数（1 到 86400），当 action=set_timer 时必填。",
						},
					},
					"required": []string{"action"},
				},
			},
		},
		{
			"type": "function",
			"function": map[string]any{
				"name":        "control_voiceprint_gate",
				"description": "开启、关闭或查询音箱本地声纹识别门禁（仅允许授权成员对话）。",
				"parameters": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"action": map[string]any{
							"type":        "string",
							"enum":        []string{"enable", "disable", "status"},
							"description": "enable=开启声纹门禁，disable=关闭声纹门禁，status=查询当前状态。",
						},
					},
					"required": []string{"action"},
				},
			},
		},
		{
			"type": "function",
			"function": map[string]any{
				"name":        "control_bluetooth_discovery",
				"description": "开启或关闭音箱蓝牙可发现配对模式（方便手机搜索连接蓝牙音箱），或查询配对窗口状态。",
				"parameters": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"action": map[string]any{
							"type":        "string",
							"enum":        []string{"open", "close", "status"},
							"description": "open=开启蓝牙发现/配对窗口（持续约120秒），close=关闭蓝牙发现窗口，status=查询状态。",
						},
					},
					"required": []string{"action"},
				},
			},
		},
		{
			"type": "function",
			"function": map[string]any{
				"name":        "control_airplay",
				"description": "开启、关闭或查询音箱 AirPlay 隔空播放接收服务。",
				"parameters": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"action": map[string]any{
							"type":        "string",
							"enum":        []string{"enable", "disable", "status"},
							"description": "enable=开启 AirPlay，disable=关闭 AirPlay，status=查询当前 AirPlay 状态。",
						},
					},
					"required": []string{"action"},
				},
			},
		},
		{
			"type": "function",
			"function": map[string]any{
				"name":        "control_conversation_mode",
				"description": "切换音箱的连续对话与单次对话模式，或调整连续对话等待时间（5 到 120 秒），也可查询当前模式。",
				"parameters": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"mode": map[string]any{
							"type":        "string",
							"enum":        []string{"continuous", "single", "status"},
							"description": "continuous=开启连续对话模式，single=切换为单次对话模式（一问一答后自动待机），status=查询当前模式和等待时间。",
						},
						"timeout_sec": map[string]any{
							"type":        "integer",
							"minimum":     5,
							"maximum":     120,
							"description": "可选，连续对话等待下一句话的超时秒数（5 到 120 秒）。",
						},
					},
					"required": []string{"mode"},
				},
			},
		},
		{
			"type": "function",
			"function": map[string]any{
				"name":        "end_conversation",
				"description": "当用户要求闭嘴、退下、你走吧、别说了、下去吧、安静、没事了、不用了、再见、拜拜、结束对话等停止对话的语义时立即调用。调用后立刻静默退出对话，绝不发出任何回复或声音。",
				"parameters": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"reason": map[string]any{
							"type":        "string",
							"description": "可选，用户结束对话的简短原因。",
						},
					},
				},
			},
		},
	}
}

func formatAssistantClockContext(now time.Time) string {
	speakerClock.Lock()
	local := speakerClock.settings.local(now)
	speakerClock.Unlock()
	weekdays := [...]string{"星期日", "星期一", "星期二", "星期三", "星期四", "星期五", "星期六"}
	return fmt.Sprintf("当前本地时间：%s（%s）。你可以调用本地设备工具来控制音箱音量、设定/管理闹钟和倒计时、开关声纹识别门禁、开关蓝牙配对发现、开关 AirPlay，以及切换连续对话/单次对话模式和调整连续对话等待时间。当用户表达闭嘴、退下、你走吧、别说了、不用了、没事了、再见等结束对话意图时，请直接调用 end_conversation 工具，不要输出任何文字。",
		local.Format("2006-01-02 15:04"), weekdays[local.Weekday()])
}

func bluetoothPowered() bool {
	out, err := command(2, "hciconfig", "hci0")
	return err == nil && strings.Contains(out, "UP RUNNING")
}

func marshalToolResult(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return `{"ok":false,"error":"marshal error"}`
	}
	return string(b)
}

func executeAssistantToolCallDefault(name, rawArgs string) string {
	args := strings.TrimSpace(rawArgs)
	if args == "" {
		args = "{}"
	}
	switch name {
	case "control_volume":
		var p struct {
			Action  string `json:"action"`
			Percent *int   `json:"percent"`
			Steps   int    `json:"steps"`
		}
		if err := json.Unmarshal([]byte(args), &p); err != nil {
			return marshalToolResult(map[string]any{"ok": false, "error": "invalid arguments"})
		}
		var err error
		switch p.Action {
		case "set":
			if p.Percent == nil {
				return marshalToolResult(map[string]any{"ok": false, "error": "missing percent"})
			}
			val := max(0, min(100, *p.Percent))
			err = changeCMCCAudio("volume-percent", val, nil)
		case "up", "down":
			steps := p.Steps
			if steps < 1 {
				steps = 1
			}
			if steps > 5 {
				steps = 5
			}
			dir := 1
			if p.Action == "down" {
				dir = -1
			}
			for i := 0; i < steps && err == nil; i++ {
				err = changeCMCCAudio("volume-step", dir, nil)
			}
		case "mute":
			err = changeCMCCAudio("media-mute", 1, nil)
		case "unmute":
			err = changeCMCCAudio("media-mute", 0, nil)
		case "get":
		default:
			return marshalToolResult(map[string]any{"ok": false, "error": "unsupported volume action"})
		}
		st, _ := cmccSnapshot()
		if err != nil {
			return marshalToolResult(map[string]any{"ok": false, "error": err.Error(), "percent": st.audiblePercent(), "muted": st.MediaMuted})
		}
		return marshalToolResult(map[string]any{"ok": true, "percent": st.audiblePercent(), "muted": st.MediaMuted, "step": st.Step})

	case "manage_alarm":
		var p struct {
			Action  string `json:"action"`
			At      string `json:"at"`
			Repeat  string `json:"repeat"`
			Seconds int    `json:"seconds"`
		}
		if err := json.Unmarshal([]byte(args), &p); err != nil {
			return marshalToolResult(map[string]any{"ok": false, "error": "invalid arguments"})
		}
		now := time.Now()
		var err error
		switch p.Action {
		case "add_alarm":
			rep := p.Repeat
			if rep == "" {
				rep = "once"
			}
			err = speakerClock.change(alarmCommand{Action: "add", At: p.At, Repeat: rep}, now)
		case "delete_alarm":
			rep := p.Repeat
			if rep == "" {
				// Match any repeat type for that time if caller did not specify repeat.
				speakerClock.Lock()
				var matched string
				for _, e := range speakerClock.settings.Entries {
					if e.At == p.At {
						matched = e.Repeat
						break
					}
				}
				speakerClock.Unlock()
				if matched != "" {
					rep = matched
				} else {
					rep = "once"
				}
			}
			err = speakerClock.change(alarmCommand{Action: "delete", At: p.At, Repeat: rep}, now)
		case "set_timer":
			err = speakerClock.change(alarmCommand{Action: "timer", Seconds: p.Seconds}, now)
		case "cancel_timer":
			err = speakerClock.change(alarmCommand{Action: "cancel"}, now)
		case "stop_ringing":
			err = speakerClock.change(alarmCommand{Action: "stop"}, now)
		case "list":
		default:
			return marshalToolResult(map[string]any{"ok": false, "error": "unsupported alarm action"})
		}
		view := speakerClock.view(now)
		if err != nil {
			return marshalToolResult(map[string]any{"ok": false, "error": err.Error(), "alarms": view})
		}
		return marshalToolResult(map[string]any{"ok": true, "alarms": view})

	case "control_voiceprint_gate":
		var p struct {
			Action string `json:"action"`
		}
		if err := json.Unmarshal([]byte(args), &p); err != nil {
			return marshalToolResult(map[string]any{"ok": false, "error": "invalid arguments"})
		}
		var err error
		switch p.Action {
		case "enable":
			en := true
			err = voicePrint.updateConfig(voiceprintConfigPatch{Enabled: &en})
		case "disable":
			en := false
			err = voicePrint.updateConfig(voiceprintConfigPatch{Enabled: &en})
		case "status":
		default:
			return marshalToolResult(map[string]any{"ok": false, "error": "unsupported voiceprint action"})
		}
		cfg := voicePrint.configSnapshot()
		enrolled := 0
		for _, m := range cfg.Members {
			if len(m.Mean) > 0 {
				enrolled++
			}
		}
		if err != nil {
			return marshalToolResult(map[string]any{"ok": false, "error": err.Error(), "enabled": cfg.Enabled, "enrolledMembers": enrolled})
		}
		return marshalToolResult(map[string]any{
			"ok":              true,
			"enabled":         cfg.Enabled,
			"enrolledMembers": enrolled,
			"allowUnknown":    cfg.AllowUnknown,
			"active":          voicePrint.hasActivePolicy(),
		})

	case "control_bluetooth_discovery":
		var p struct {
			Action string `json:"action"`
		}
		if err := json.Unmarshal([]byte(args), &p); err != nil {
			return marshalToolResult(map[string]any{"ok": false, "error": "invalid arguments"})
		}
		var err error
		switch p.Action {
		case "open":
			if !bluetoothPowered() {
				err = setBluetoothPower(true)
			}
			if err == nil {
				err = openPairWindow()
			}
		case "close":
			stopPairWindow()
		case "status":
		default:
			return marshalToolResult(map[string]any{"ok": false, "error": "unsupported bluetooth action"})
		}
		st := pairStatus()
		if err != nil {
			return marshalToolResult(map[string]any{"ok": false, "error": err.Error(), "powered": bluetoothPowered(), "discoverable": st["open"]})
		}
		return marshalToolResult(map[string]any{"ok": true, "powered": bluetoothPowered(), "discoverable": st["open"]})

	case "control_airplay":
		var p struct {
			Action string `json:"action"`
		}
		if err := json.Unmarshal([]byte(args), &p); err != nil {
			return marshalToolResult(map[string]any{"ok": false, "error": "invalid arguments"})
		}
		var err error
		switch p.Action {
		case "enable":
			err = setReceiverOption("airplay.enabled", "on")
		case "disable":
			err = setReceiverOption("airplay.enabled", "off")
		case "status":
		default:
			return marshalToolResult(map[string]any{"ok": false, "error": "unsupported airplay action"})
		}
		cur := receiverOption("airplay.enabled")
		if err != nil {
			return marshalToolResult(map[string]any{"ok": false, "error": err.Error(), "enabled": cur == "on"})
		}
		return marshalToolResult(map[string]any{"ok": true, "enabled": cur == "on", "name": receiverOption("airplay.name")})

	case "control_conversation_mode":
		var p struct {
			Mode       string `json:"mode"`
			TimeoutSec *int   `json:"timeout_sec"`
		}
		if err := json.Unmarshal([]byte(args), &p); err != nil {
			return marshalToolResult(map[string]any{"ok": false, "error": "invalid arguments"})
		}
		var enabledPtr *bool
		switch p.Mode {
		case "continuous":
			v := true
			enabledPtr = &v
		case "single":
			v := false
			enabledPtr = &v
		case "status", "":
		default:
			return marshalToolResult(map[string]any{"ok": false, "error": "unsupported conversation mode"})
		}
		var cfg aiAssistantConfig
		var err error
		if enabledPtr != nil || p.TimeoutSec != nil {
			cfg, err = aiAssistant.setContinuousSettings(enabledPtr, p.TimeoutSec)
		} else {
			cfg = aiAssistant.configCopy()
		}
		modeLabel := "single"
		if cfg.ContinuousEnabled {
			modeLabel = "continuous"
		}
		if err != nil {
			return marshalToolResult(map[string]any{"ok": false, "error": err.Error(), "mode": modeLabel, "continuousEnabled": cfg.ContinuousEnabled, "timeoutSec": cfg.ContinuousTimeoutSec})
		}
		return marshalToolResult(map[string]any{"ok": true, "mode": modeLabel, "continuousEnabled": cfg.ContinuousEnabled, "timeoutSec": cfg.ContinuousTimeoutSec})

	case "end_conversation":
		return marshalToolResult(map[string]any{"ok": true, "silentStop": true})

	default:
		return marshalToolResult(map[string]any{"ok": false, "error": "unknown tool: " + name})
	}
}

func streamOpenAIChatOnce(ctx context.Context, client *http.Client, endpoint, apiKey, modelName string, messages []chatMsg, tools []map[string]any, onDelta func(string) error) (string, []chatToolCall, int, error) {
	payload := map[string]any{
		"model":    modelName,
		"messages": messages,
		"stream":   true,
	}
	if len(tools) > 0 {
		payload["tools"] = tools
		payload["tool_choice"] = "auto"
	}
	reqBody, err := json.Marshal(payload)
	if err != nil {
		return "", nil, 0, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(reqBody))
	if err != nil {
		return "", nil, 0, err
	}
	req.Header.Set("Authorization", "Bearer "+apiKey)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")

	resp, err := client.Do(req)
	if err != nil {
		return "", nil, 0, err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return "", nil, resp.StatusCode, fmt.Errorf("LLM HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	var full strings.Builder
	var toolOrder []int
	toolMap := map[int]*chatToolCall{}

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || !strings.HasPrefix(line, "data:") {
			continue
		}
		raw := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if raw == "[DONE]" {
			break
		}
		var evt struct {
			Choices []struct {
				Delta struct {
					Content          string `json:"content"`
					ReasoningContent string `json:"reasoning_content"`
					ToolCalls        []struct {
						Index    int    `json:"index"`
						ID       string `json:"id"`
						Type     string `json:"type"`
						Function struct {
							Name      string `json:"name"`
							Arguments string `json:"arguments"`
						} `json:"function"`
					} `json:"tool_calls"`
				} `json:"delta"`
			} `json:"choices"`
			Error *struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal([]byte(raw), &evt) != nil {
			continue
		}
		if evt.Error != nil && evt.Error.Message != "" {
			return full.String(), nil, resp.StatusCode, errors.New(evt.Error.Message)
		}
		if len(evt.Choices) == 0 {
			continue
		}
		d := evt.Choices[0].Delta
		for _, tc := range d.ToolCalls {
			acc, exists := toolMap[tc.Index]
			if !exists {
				acc = &chatToolCall{Type: "function"}
				toolMap[tc.Index] = acc
				toolOrder = append(toolOrder, tc.Index)
			}
			if tc.ID != "" {
				acc.ID = tc.ID
			}
			if tc.Type != "" {
				acc.Type = tc.Type
			}
			if tc.Function.Name != "" {
				acc.Function.Name += tc.Function.Name
			}
			if tc.Function.Arguments != "" {
				acc.Function.Arguments += tc.Function.Arguments
			}
		}
		if d.Content != "" {
			full.WriteString(d.Content)
			if onDelta != nil {
				if err := onDelta(d.Content); err != nil {
					return full.String(), nil, resp.StatusCode, err
				}
			}
		}
	}
	if err := scanner.Err(); err != nil && ctx.Err() == nil {
		return full.String(), nil, resp.StatusCode, err
	}
	var calls []chatToolCall
	for _, idx := range toolOrder {
		if acc := toolMap[idx]; acc != nil && acc.Function.Name != "" {
			if acc.ID == "" {
				acc.ID = fmt.Sprintf("call_%d", idx)
			}
			calls = append(calls, *acc)
		}
	}
	return full.String(), calls, resp.StatusCode, nil
}

// streamOpenAIChatWithTools streams an OpenAI-compatible chat completion with
// local device tool execution (up to 3 tool rounds). If the upstream model does
// not support tools (HTTP 400), it automatically falls back to plain chat.
func streamOpenAIChatWithTools(ctx context.Context, client *http.Client, endpoint, apiKey, modelName string, messages []chatMsg, onDelta func(string) error) (string, error) {
	tools := assistantDeviceTools()
	work := make([]chatMsg, len(messages))
	copy(work, messages)

	var combined strings.Builder
	for round := 0; round < 3; round++ {
		text, calls, status, err := streamOpenAIChatOnce(ctx, client, endpoint, apiKey, modelName, work, tools, onDelta)
		if err != nil {
			if round == 0 && status == http.StatusBadRequest && len(tools) > 0 {
				log.Printf("AI assistant tools rejected by upstream (%v); retrying without tools", err)
				return streamOpenAIChat(ctx, client, endpoint, apiKey, modelName, messages, onDelta)
			}
			return combined.String(), err
		}
		if text != "" {
			combined.WriteString(text)
		}
		if len(calls) == 0 {
			return combined.String(), nil
		}
		work = append(work, chatMsg{
			Role:      "assistant",
			Content:   text,
			ToolCalls: calls,
		})
		for _, tc := range calls {
			if tc.Function.Name == "end_conversation" {
				log.Printf("AI assistant tool call end_conversation(%s) -> silent stop", tc.Function.Arguments)
				return "", errAssistantSilentStop
			}
			res := assistantToolExecutor(tc.Function.Name, tc.Function.Arguments)
			log.Printf("AI assistant tool call %s(%s) -> %s", tc.Function.Name, tc.Function.Arguments, res)
			work = append(work, chatMsg{
				Role:       "tool",
				ToolCallID: tc.ID,
				Content:    res,
			})
		}
	}
	return combined.String(), nil
}
