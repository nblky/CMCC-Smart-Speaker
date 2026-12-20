// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"bufio"
	"bytes"
	"context"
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
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	voiceprintConfigFile = "voiceprints.json"
	defaultSVModelPath   = "/run/cmcc-s1-data/models/speaker-embedding.onnx"
	defaultSVSockPath    = "/run/cmcc-sherpa-wake/sv.sock"
	maxVoiceprintMembers = 8
	maxVoiceprintSamples = 5
	maxVoiceprintLogs    = 20
)

var (
	svSockPath     = defaultSVSockPath
	svModelDefault = defaultSVModelPath
)

type voiceprintMember struct {
	ID        string      `json:"id"`
	Name      string      `json:"name"`
	Note      string      `json:"note,omitempty"`
	AllowChat bool        `json:"allowChat"`
	Samples   [][]float32 `json:"samples,omitempty"`
	Mean      []float32   `json:"mean,omitempty"`
	UpdatedAt int64       `json:"updatedAt,omitempty"`
}

type voiceprintMemberView struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Note        string `json:"note,omitempty"`
	AllowChat   bool   `json:"allowChat"`
	SampleCount int    `json:"sampleCount"`
	Enrolled    bool   `json:"enrolled"`
	UpdatedAt   int64  `json:"updatedAt,omitempty"`
}

type voiceprintConfig struct {
	Enabled              bool               `json:"enabled"`
	ModelPath            string             `json:"modelPath"`
	Threads              int                `json:"threads"`
	AllowUnknown         bool               `json:"allowUnknown"`
	InjectSpeakerContext bool               `json:"injectSpeakerContext"`
	Sensitivity          string             `json:"sensitivity"`  // "loose", "standard", "strict"
	RejectAction         string             `json:"rejectAction"` // "silent", "flash", "prompt"
	BypassButton         bool               `json:"bypassButton"`
	Members              []voiceprintMember `json:"members"`
}

type voiceprintScore struct {
	MemberID   string  `json:"memberId"`
	MemberName string  `json:"memberName"`
	Score      float64 `json:"score"`
	AllowChat  bool    `json:"allowChat"`
}

type voiceprintVerdict struct {
	Checked      bool              `json:"checked"`
	Active       bool              `json:"active"`
	Allowed      bool              `json:"allowed"`
	GreyZone     bool              `json:"greyZone"`
	Matched      bool              `json:"matched"`
	MemberID     string            `json:"memberId,omitempty"`
	MemberName   string            `json:"memberName,omitempty"`
	MemberNote   string            `json:"memberNote,omitempty"`
	Score        float64           `json:"score"`
	LatencyMs    int64             `json:"latencyMs,omitempty"`
	Reason       string            `json:"reason,omitempty"`
	CandidateTop []voiceprintScore `json:"scores,omitempty"`
}

type voiceprintLogEntry struct {
	Timestamp  int64   `json:"timestamp"`
	Source     string  `json:"source"`
	Matched    bool    `json:"matched"`
	MemberName string  `json:"memberName,omitempty"`
	Score      float64 `json:"score"`
	Allowed    bool    `json:"allowed"`
	Reason     string  `json:"reason,omitempty"`
	LatencyMs  int64   `json:"latencyMs,omitempty"`
}

type voiceprintEnrollStatus struct {
	Active    bool   `json:"active"`
	MemberID  string `json:"memberId,omitempty"`
	Name      string `json:"name,omitempty"`
	Step      int    `json:"step"`
	Total     int    `json:"total"`
	Listening bool   `json:"listening"`
	Prompt    string `json:"prompt,omitempty"`
	Message   string `json:"message,omitempty"`
	Error     string `json:"error,omitempty"`
	Done      bool   `json:"done"`
}

type voiceprintTestStatus struct {
	Active    bool               `json:"active"`
	Listening bool               `json:"listening"`
	Message   string             `json:"message,omitempty"`
	Error     string             `json:"error,omitempty"`
	Result    *voiceprintVerdict `json:"result,omitempty"`
}

type svDaemonStatus struct {
	OK          bool   `json:"ok"`
	Loaded      bool   `json:"loaded"`
	Dim         int    `json:"dim"`
	Threads     int    `json:"threads"`
	Model       string `json:"model"`
	WakeSeq     uint32 `json:"wakeSeq"`
	WakeSamples int    `json:"wakeSamples"`
	Error       string `json:"error,omitempty"`
}

type svEmbedReply struct {
	OK        bool      `json:"ok"`
	Dim       int       `json:"dim"`
	Ms        int64     `json:"ms"`
	Samples   int       `json:"samples"`
	WakeSeq   uint32    `json:"wakeSeq"`
	Embedding []float32 `json:"embedding"`
	Error     string    `json:"error,omitempty"`
}

type voiceprintManager struct {
	mu       sync.Mutex
	cfg      voiceprintConfig
	logs     []voiceprintLogEntry
	enroll   voiceprintEnrollStatus
	enrollCx context.CancelFunc
	test     voiceprintTestStatus
	testCx   context.CancelFunc

	wakeGateMu     sync.Mutex
	wakeGateSeq    uint64
	wakeGateStage  int
	wakeGateResult voiceprintVerdict
	wakeGateValid  bool
	wakeRejectSeq  uint64

	// embedFunc allows unit tests to stub sherpa-wake sv.sock without a real daemon.
	embedFunc func(pcm []byte) ([]float32, int64, error)
}

var voicePrint = newVoiceprintManager()

func defaultVoiceprintConfig() voiceprintConfig {
	return voiceprintConfig{
		Enabled:              false,
		ModelPath:            svModelDefault,
		Threads:              2,
		AllowUnknown:         false,
		InjectSpeakerContext: true,
		Sensitivity:          "standard",
		RejectAction:         "flash",
		BypassButton:         true,
		Members:              []voiceprintMember{},
	}
}

func newVoiceprintManager() *voiceprintManager {
	return &voiceprintManager{
		cfg: defaultVoiceprintConfig(),
	}
}

func (m *voiceprintManager) load() {
	def := defaultVoiceprintConfig()
	if data, err := os.ReadFile(filepath.Join(configDir, voiceprintConfigFile)); err == nil {
		var saved voiceprintConfig
		stored := struct {
			*voiceprintConfig
			InjectSpeakerContext *bool `json:"injectSpeakerContext"`
			BypassButton         *bool `json:"bypassButton"`
		}{voiceprintConfig: &saved}
		if json.Unmarshal(data, &stored) == nil {
			if saved.ModelPath == "" {
				saved.ModelPath = def.ModelPath
			}
			if saved.Threads < 1 || saved.Threads > 4 {
				saved.Threads = def.Threads
			}
			switch saved.Sensitivity {
			case "loose", "standard", "strict":
			default:
				saved.Sensitivity = def.Sensitivity
			}
			switch saved.RejectAction {
			case "silent", "flash", "prompt":
			default:
				saved.RejectAction = def.RejectAction
			}
			if stored.InjectSpeakerContext == nil {
				saved.InjectSpeakerContext = true
			} else {
				saved.InjectSpeakerContext = *stored.InjectSpeakerContext
			}
			if stored.BypassButton == nil {
				saved.BypassButton = true
			} else {
				saved.BypassButton = *stored.BypassButton
			}
			if len(saved.Members) > maxVoiceprintMembers {
				saved.Members = saved.Members[:maxVoiceprintMembers]
			}
			def = saved
		}
	}
	m.mu.Lock()
	m.cfg = def
	m.mu.Unlock()
	if def.Enabled {
		go m.syncDaemonModel()
	}
}

func (m *voiceprintManager) saveLocked() error {
	raw, err := json.MarshalIndent(m.cfg, "", "  ")
	if err != nil {
		return err
	}
	return saveSetting(voiceprintConfigFile, append(raw, '\n'))
}

func (m *voiceprintManager) thresholds(sens string) (low, high float64) {
	switch sens {
	case "loose":
		return 0.42, 0.56
	case "strict":
		return 0.55, 0.68
	default:
		return 0.48, 0.62
	}
}

func (m *voiceprintManager) configSnapshot() voiceprintConfig {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := m.cfg
	cp.Members = slices.Clone(m.cfg.Members)
	return cp
}

func (m *voiceprintManager) isCapturing() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.enroll.Active || m.test.Active
}

func (m *voiceprintManager) isEnrolling() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.enroll.Active
}

func (m *voiceprintManager) hasActivePolicy() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.cfg.Enabled {
		return false
	}
	for _, mem := range m.cfg.Members {
		if len(mem.Mean) > 0 {
			return true
		}
	}
	return false
}

func (m *voiceprintManager) bypassButtonAllowed() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return !m.cfg.Enabled || m.cfg.BypassButton
}

func svDialCommand(header string, payload []byte, timeout time.Duration) ([]byte, error) {
	conn, err := net.DialTimeout("unix", svSockPath, time.Second)
	if err != nil {
		return nil, fmt.Errorf("voiceprint daemon unavailable: %w", err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(timeout))
	if _, err := io.WriteString(conn, header+"\n"); err != nil {
		return nil, err
	}
	if len(payload) > 0 {
		if _, err := conn.Write(payload); err != nil {
			return nil, err
		}
	}
	return io.ReadAll(conn)
}

func svQueryStatus() (svDaemonStatus, error) {
	var st svDaemonStatus
	raw, err := svDialCommand("STATUS", nil, 2*time.Second)
	if err != nil {
		return st, err
	}
	if err := json.Unmarshal(raw, &st); err != nil {
		return st, err
	}
	return st, nil
}

func svLoadModel(modelPath string, threads int) (svDaemonStatus, error) {
	var st svDaemonStatus
	raw, err := svDialCommand(fmt.Sprintf("LOAD %d %s", threads, modelPath), nil, 15*time.Second)
	if err != nil {
		return st, err
	}
	if err := json.Unmarshal(raw, &st); err != nil {
		return st, err
	}
	if !st.OK {
		return st, errors.New(st.Error)
	}
	return st, nil
}

func svUnloadModel() error {
	_, err := svDialCommand("UNLOAD", nil, 3*time.Second)
	return err
}

func svLastWakePCM() (uint32, []byte, error) {
	conn, err := net.DialTimeout("unix", svSockPath, time.Second)
	if err != nil {
		return 0, nil, err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
	if _, err := io.WriteString(conn, "LAST_WAKE_PCM\n"); err != nil {
		return 0, nil, err
	}
	var meta [8]byte
	if _, err := io.ReadFull(conn, meta[:]); err != nil {
		return 0, nil, err
	}
	seq := binary.LittleEndian.Uint32(meta[0:4])
	nbytes := binary.LittleEndian.Uint32(meta[4:8])
	if nbytes == 0 || nbytes > 16000*4*2 {
		return seq, nil, nil
	}
	pcm := make([]byte, nbytes)
	if _, err := io.ReadFull(conn, pcm); err != nil {
		return seq, nil, err
	}
	return seq, pcm, nil
}

func (m *voiceprintManager) syncDaemonModel() {
	cfg := m.configSnapshot()
	if !cfg.Enabled {
		_ = svUnloadModel()
		return
	}
	if !exists(cfg.ModelPath) {
		return
	}
	// Retry briefly on boot while sherpa-wake daemon finishes starting.
	for i := 0; i < 10; i++ {
		if _, err := svLoadModel(cfg.ModelPath, cfg.Threads); err == nil {
			return
		}
		time.Sleep(time.Second)
	}
}

func (m *voiceprintManager) ensureModelLoaded() error {
	cfg := m.configSnapshot()
	if !exists(cfg.ModelPath) {
		return fmt.Errorf("声纹模型文件不存在: %s", cfg.ModelPath)
	}
	st, err := svQueryStatus()
	if err != nil {
		return err
	}
	if st.Loaded && st.Model == cfg.ModelPath {
		return nil
	}
	_, err = svLoadModel(cfg.ModelPath, cfg.Threads)
	return err
}

func (m *voiceprintManager) computeEmbedding(pcm []byte) ([]float32, int64, error) {
	if m.embedFunc != nil {
		return m.embedFunc(pcm)
	}
	if err := m.ensureModelLoaded(); err != nil {
		return nil, 0, err
	}
	raw, err := svDialCommand(fmt.Sprintf("EMBED %d", len(pcm)), pcm, 8*time.Second)
	if err != nil {
		return nil, 0, err
	}
	var rep svEmbedReply
	if err := json.Unmarshal(raw, &rep); err != nil {
		return nil, 0, err
	}
	if !rep.OK {
		return nil, 0, errors.New(rep.Error)
	}
	return normalizeVec32(rep.Embedding), rep.Ms, nil
}

func (m *voiceprintManager) computeWakeEmbedding() ([]float32, uint32, int64, error) {
	if m.embedFunc != nil {
		vec, ms, err := m.embedFunc(nil)
		return vec, 0, ms, err
	}
	if err := m.ensureModelLoaded(); err != nil {
		return nil, 0, 0, err
	}
	raw, err := svDialCommand("EMBED_WAKE", nil, 8*time.Second)
	if err != nil {
		return nil, 0, 0, err
	}
	var rep svEmbedReply
	if err := json.Unmarshal(raw, &rep); err != nil {
		return nil, 0, 0, err
	}
	if !rep.OK {
		return nil, 0, 0, errors.New(rep.Error)
	}
	return normalizeVec32(rep.Embedding), rep.WakeSeq, rep.Ms, nil
}

func normalizeVec32(v []float32) []float32 {
	var sq float64
	for _, x := range v {
		sq += float64(x) * float64(x)
	}
	if sq <= 1e-12 {
		return v
	}
	inv := float32(1.0 / math.Sqrt(sq))
	out := make([]float32, len(v))
	for i, x := range v {
		out[i] = x * inv
	}
	return out
}

func cosineSim32(a, b []float32) float64 {
	if len(a) == 0 || len(a) != len(b) {
		return 0
	}
	var dot, na, nb float64
	for i := range a {
		fa, fb := float64(a[i]), float64(b[i])
		dot += fa * fb
		na += fa * fa
		nb += fb * fb
	}
	if na <= 1e-12 || nb <= 1e-12 {
		return 0
	}
	return dot / math.Sqrt(na*nb)
}

func meanVec32(samples [][]float32) []float32 {
	if len(samples) == 0 {
		return nil
	}
	dim := len(samples[0])
	acc := make([]float64, dim)
	valid := 0
	for _, s := range samples {
		if len(s) != dim {
			continue
		}
		for i, v := range s {
			acc[i] += float64(v)
		}
		valid++
	}
	if valid == 0 {
		return nil
	}
	out := make([]float32, dim)
	for i, v := range acc {
		out[i] = float32(v / float64(valid))
	}
	return normalizeVec32(out)
}

func scoreMemberEmbedding(emb []float32, mem voiceprintMember) float64 {
	meanScore := cosineSim32(emb, mem.Mean)
	if len(mem.Samples) == 0 {
		return meanScore
	}
	bestSample := -1.0
	for _, s := range mem.Samples {
		if sc := cosineSim32(emb, s); sc > bestSample {
			bestSample = sc
		}
	}
	return 0.65*meanScore + 0.35*bestSample
}

// evaluateEmbedding scores an embedding against all enrolled members and applies
// the user's granular authorization rules (per-member allowChat + allowUnknown).
// stage: 1 = short wake-word instant gate, 2 = full utterance confirmation.
func (m *voiceprintManager) evaluateEmbedding(emb []float32, stage int, latencyMs int64, source string, recordLog bool) voiceprintVerdict {
	cfg := m.configSnapshot()
	var enrolled []voiceprintMember
	for _, mem := range cfg.Members {
		if len(mem.Mean) > 0 {
			enrolled = append(enrolled, mem)
		}
	}
	if !cfg.Enabled || len(enrolled) == 0 {
		return voiceprintVerdict{Active: false, Allowed: true}
	}

	low, high := m.thresholds(cfg.Sensitivity)
	scores := make([]voiceprintScore, 0, len(enrolled))
	var bestMem voiceprintMember
	bestScore := -1.0
	secondScore := -1.0
	for _, mem := range enrolled {
		sc := scoreMemberEmbedding(emb, mem)
		scores = append(scores, voiceprintScore{
			MemberID:   mem.ID,
			MemberName: mem.Name,
			Score:      math.Round(sc*1000) / 1000,
			AllowChat:  mem.AllowChat,
		})
		if sc > bestScore {
			secondScore = bestScore
			bestScore = sc
			bestMem = mem
		} else if sc > secondScore {
			secondScore = sc
		}
	}
	slices.SortFunc(scores, func(a, b voiceprintScore) int {
		if a.Score > b.Score {
			return -1
		}
		if a.Score < b.Score {
			return 1
		}
		return 0
	})

	v := voiceprintVerdict{
		Checked:      true,
		Active:       true,
		Score:        math.Round(bestScore*1000) / 1000,
		LatencyMs:    latencyMs,
		CandidateTop: scores,
	}

	marginTight := len(enrolled) >= 2 && (bestScore-secondScore) < 0.04
	if bestScore >= high && !marginTight {
		v.Matched = true
		v.MemberID = bestMem.ID
		v.MemberName = bestMem.Name
		v.MemberNote = bestMem.Note
		v.Allowed = bestMem.AllowChat
		if !v.Allowed {
			v.Reason = fmt.Sprintf("成员「%s」已关闭对话权限", bestMem.Name)
		}
	} else if bestScore >= low {
		if stage == 1 {
			v.GreyZone = true
			v.Matched = true
			v.MemberID = bestMem.ID
			v.MemberName = bestMem.Name
			v.MemberNote = bestMem.Note
			v.Allowed = bestMem.AllowChat || cfg.AllowUnknown
			if !v.Allowed {
				v.Reason = fmt.Sprintf("疑似「%s」但未开启对话权限", bestMem.Name)
			}
		} else {
			mid := 0.5 * (low + high)
			if bestScore >= mid {
				v.Matched = true
				v.MemberID = bestMem.ID
				v.MemberName = bestMem.Name
				v.MemberNote = bestMem.Note
				v.Allowed = bestMem.AllowChat
				if !v.Allowed {
					v.Reason = fmt.Sprintf("成员「%s」已关闭对话权限", bestMem.Name)
				}
			} else {
				v.Matched = false
				v.Allowed = cfg.AllowUnknown
				if !v.Allowed {
					v.Reason = "声纹相似度不足，且未开启访客对话"
				}
			}
		}
	} else {
		v.Matched = false
		v.Allowed = cfg.AllowUnknown
		if !v.Allowed {
			v.Reason = "未注册说话人，已拦截对话"
		}
	}

	if recordLog {
		m.appendLog(voiceprintLogEntry{
			Timestamp:  time.Now().Unix(),
			Source:     source,
			Matched:    v.Matched,
			MemberName: v.MemberName,
			Score:      v.Score,
			Allowed:    v.Allowed,
			Reason:     v.Reason,
			LatencyMs:  latencyMs,
		})
	}
	return v
}

func (m *voiceprintManager) appendLog(entry voiceprintLogEntry) {
	m.mu.Lock()
	m.logs = append([]voiceprintLogEntry{entry}, m.logs...)
	if len(m.logs) > maxVoiceprintLogs {
		m.logs = m.logs[:maxVoiceprintLogs]
	}
	m.mu.Unlock()
}

// VerifyWake runs Stage-1 verification on the snapshotted wake-word audio.
func (m *voiceprintManager) VerifyWake(source string) voiceprintVerdict {
	return m.VerifyWakeStage(1, source)
}

// VerifyWakeStage runs voiceprint verification on the snapshotted wake-word audio
// using the requested stage (1 = tentative grey-zone allowed for cloud Stage-2,
// 2 = strict single-stage final decision for HA mode).
func (m *voiceprintManager) VerifyWakeStage(stage int, source string) voiceprintVerdict {
	if !m.hasActivePolicy() {
		return voiceprintVerdict{Active: false, Allowed: true}
	}
	emb, _, ms, err := m.computeWakeEmbedding()
	if err != nil {
		log.Printf("voiceprint wake check skipped (%v); failing open", err)
		return voiceprintVerdict{Active: false, Allowed: true, Reason: err.Error()}
	}
	return m.evaluateEmbedding(emb, stage, ms, source, true)
}

// VerifyPCM runs Stage-2 (or HA) verification on 16 kHz S16_LE mono PCM bytes.
func (m *voiceprintManager) VerifyPCM(pcm []byte, stage int, source string) voiceprintVerdict {
	if !m.hasActivePolicy() {
		return voiceprintVerdict{Active: false, Allowed: true}
	}
	if len(pcm) < 6400 {
		return voiceprintVerdict{Active: false, Allowed: true, Reason: "audio too short"}
	}
	emb, ms, err := m.computeEmbedding(pcm)
	if err != nil {
		log.Printf("voiceprint pcm check skipped (%v); failing open", err)
		return voiceprintVerdict{Active: false, Allowed: true, Reason: err.Error()}
	}
	return m.evaluateEmbedding(emb, stage, ms, source, true)
}

// VerifyWakeOnce runs at most one CAM++ verification for a given sherpa-wake
// match sequence so wake-ring lighting, AI assistant, and HA all share the same
// decision without running duplicate inferences or duplicate log entries.
func (m *voiceprintManager) VerifyWakeOnce(seq uint64, stage int, source string) voiceprintVerdict {
	if !m.hasActivePolicy() {
		return voiceprintVerdict{Active: false, Allowed: true}
	}
	m.wakeGateMu.Lock()
	defer m.wakeGateMu.Unlock()
	if seq > 0 && m.wakeGateValid && m.wakeGateSeq == seq && m.wakeGateStage == stage {
		return m.wakeGateResult
	}
	verdict := m.VerifyWakeStage(stage, source)
	if seq > 0 {
		m.wakeGateSeq = seq
		m.wakeGateStage = stage
		m.wakeGateResult = verdict
		m.wakeGateValid = true
	}
	return verdict
}

// TriggerRejectFeedbackForSeq plays the reject visual/audio cue at most once
// per wake sequence.
func (m *voiceprintManager) TriggerRejectFeedbackForSeq(seq uint64) {
	if seq > 0 {
		m.wakeGateMu.Lock()
		if m.wakeRejectSeq == seq {
			m.wakeGateMu.Unlock()
			return
		}
		m.wakeRejectSeq = seq
		m.wakeGateMu.Unlock()
	}
	m.TriggerRejectFeedback()
}

func (m *voiceprintManager) TriggerRejectFeedback() {
	cfg := m.configSnapshot()
	switch cfg.RejectAction {
	case "flash":
		flashCMCCRejectRing()
	case "prompt":
		flashCMCCRejectRing()
		go playVoiceprintRejectTone()
	}
}

// TriggerRejectFeedbackWait plays the reject feedback synchronously and waits
// briefly for acoustic tail decay so continuous-listening VAD cannot record
// the speaker's own reject tone in a feedback loop.
func (m *voiceprintManager) TriggerRejectFeedbackWait() {
	cfg := m.configSnapshot()
	switch cfg.RejectAction {
	case "flash":
		flashCMCCRejectRing()
		time.Sleep(350 * time.Millisecond)
	case "prompt":
		flashCMCCRejectRing()
		playVoiceprintRejectTone()
		time.Sleep(450 * time.Millisecond)
	}
}

// playVoiceprintRejectTone plays a brief, gentle two-note downward tone via cmcc_prompt
// (no extra flash audio asset required, never speaks misleading status words).
func playVoiceprintRejectTone() {
	if audio, _ := cmccSnapshot(); model == "CMCC-S1" && (audio.MediaMuted || audio.Percent == 0) {
		return
	}
	const rate = 16000
	notes := [2]float64{440.0, 330.0}
	durSamples := rate / 10 // 100 ms each
	gapSamples := rate / 25 // 40 ms gap
	total := durSamples*2 + gapSamples
	pcm := make([]byte, total*2)
	writeNote := func(offset int, hz float64) {
		for i := 0; i < durSamples; i++ {
			t := float64(i) / float64(rate)
			env := math.Sin(math.Pi * float64(i) / float64(durSamples))
			v := int16(3600.0 * env * math.Sin(2*math.Pi*hz*t))
			binary.LittleEndian.PutUint16(pcm[(offset+i)*2:], uint16(v))
		}
	}
	writeNote(0, notes[0])
	writeNote(durSamples+gapSamples, notes[1])
	cmd := exec.Command("aplay", "-q", "-D", "cmcc_speaker", "-B", "80000", "-F", "20000", "-t", "raw", "-f", "S16_LE", "-r", "16000", "-c", "1")
	cmd.Stdin = bytes.NewReader(pcm)
	_ = cmd.Run()
}

// FormatSystemPrompt appends current speaker identity & role note to the LLM system prompt.
func (m *voiceprintManager) FormatSystemPrompt(base string, v voiceprintVerdict) string {
	cfg := m.configSnapshot()
	if !cfg.InjectSpeakerContext || !v.Active {
		return base
	}
	var hint string
	if v.Matched && v.MemberName != "" {
		if strings.TrimSpace(v.MemberNote) != "" {
			hint = fmt.Sprintf("当前与你对话的说话人是「%s」（%s）。请自然地结合对方身份与偏好回复，不需要每次刻意重复对方姓名。", v.MemberName, strings.TrimSpace(v.MemberNote))
		} else {
			hint = fmt.Sprintf("当前与你对话的说话人是「%s」。请自然地根据对方身份回应，不需要每次刻意重复对方姓名。", v.MemberName)
		}
	} else {
		hint = "当前与你对话的说话人是「未注册访客」，请使用礼貌通用的语气回应。"
	}
	if strings.TrimSpace(base) == "" {
		return hint
	}
	return strings.TrimSpace(base) + "\n" + hint
}

// SpeakerLabelForMessage returns the display/LLM speaker tag for a chat turn.
func (m *voiceprintManager) SpeakerLabelForMessage(v voiceprintVerdict) string {
	cfg := m.configSnapshot()
	if !cfg.InjectSpeakerContext || !v.Active {
		return ""
	}
	if v.Matched && v.MemberName != "" {
		return v.MemberName
	}
	return "未注册访客"
}

// --- WebUI Payload, Settings, CRUD, Guided Enrollment & Live Test ---

func (m *voiceprintManager) payload() map[string]any {
	m.mu.Lock()
	cfg := m.cfg
	members := make([]voiceprintMemberView, 0, len(cfg.Members))
	for _, mem := range cfg.Members {
		members = append(members, voiceprintMemberView{
			ID:          mem.ID,
			Name:        mem.Name,
			Note:        mem.Note,
			AllowChat:   mem.AllowChat,
			SampleCount: len(mem.Samples),
			Enrolled:    len(mem.Mean) > 0,
			UpdatedAt:   mem.UpdatedAt,
		})
	}
	logs := slices.Clone(m.logs)
	enroll := m.enroll
	testSt := m.test
	m.mu.Unlock()

	modelInfo := map[string]any{
		"path":   cfg.ModelPath,
		"exists": false,
		"sizeMB": 0.0,
		"loaded": false,
		"dim":    0,
	}
	if fi, err := os.Stat(cfg.ModelPath); err == nil {
		modelInfo["exists"] = true
		modelInfo["sizeMB"] = math.Round(float64(fi.Size())/(1024*1024)*10) / 10
	}
	if st, err := svQueryStatus(); err == nil {
		modelInfo["loaded"] = st.Loaded
		modelInfo["dim"] = st.Dim
		if st.Error != "" {
			modelInfo["error"] = st.Error
		}
	}

	return map[string]any{
		"enabled":              cfg.Enabled,
		"modelPath":            cfg.ModelPath,
		"threads":              cfg.Threads,
		"allowUnknown":         cfg.AllowUnknown,
		"injectSpeakerContext": cfg.InjectSpeakerContext,
		"sensitivity":          cfg.Sensitivity,
		"rejectAction":         cfg.RejectAction,
		"bypassButton":         cfg.BypassButton,
		"members":              members,
		"model":                modelInfo,
		"enroll":               enroll,
		"test":                 testSt,
		"logs":                 logs,
	}
}

type voiceprintConfigPatch struct {
	Enabled              *bool   `json:"enabled"`
	AllowUnknown         *bool   `json:"allowUnknown"`
	InjectSpeakerContext *bool   `json:"injectSpeakerContext"`
	Sensitivity          *string `json:"sensitivity"`
	RejectAction         *string `json:"rejectAction"`
	BypassButton         *bool   `json:"bypassButton"`
	Threads              *int    `json:"threads"`
}

func (m *voiceprintManager) updateConfig(p voiceprintConfigPatch) error {
	m.mu.Lock()
	next := m.cfg
	if p.Enabled != nil {
		next.Enabled = *p.Enabled
	}
	if p.AllowUnknown != nil {
		next.AllowUnknown = *p.AllowUnknown
	}
	if p.InjectSpeakerContext != nil {
		next.InjectSpeakerContext = *p.InjectSpeakerContext
	}
	if p.Sensitivity != nil {
		switch *p.Sensitivity {
		case "loose", "standard", "strict":
			next.Sensitivity = *p.Sensitivity
		default:
			m.mu.Unlock()
			return errors.New("invalid sensitivity")
		}
	}
	if p.RejectAction != nil {
		switch *p.RejectAction {
		case "silent", "flash", "prompt":
			next.RejectAction = *p.RejectAction
		default:
			m.mu.Unlock()
			return errors.New("invalid reject action")
		}
	}
	if p.BypassButton != nil {
		next.BypassButton = *p.BypassButton
	}
	if p.Threads != nil && *p.Threads >= 1 && *p.Threads <= 4 {
		next.Threads = *p.Threads
	}
	if next.Enabled && !exists(next.ModelPath) {
		m.mu.Unlock()
		return errors.New("请先上传或放置声纹模型文件 (speaker-embedding.onnx)")
	}
	old := m.cfg
	m.cfg = next
	err := m.saveLocked()
	if err != nil {
		m.cfg = old
	}
	m.mu.Unlock()
	if err != nil {
		return err
	}
	go m.syncDaemonModel()
	return nil
}

func (m *voiceprintManager) upsertMember(id, name, note string, allowChat *bool) (voiceprintMember, error) {
	name = strings.TrimSpace(name)
	note = strings.TrimSpace(note)
	if len([]rune(note)) > 80 {
		note = string([]rune(note)[:80])
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if id != "" {
		for i := range m.cfg.Members {
			if m.cfg.Members[i].ID == id {
				if name != "" {
					m.cfg.Members[i].Name = name
				}
				m.cfg.Members[i].Note = note
				if allowChat != nil {
					m.cfg.Members[i].AllowChat = *allowChat
				}
				m.cfg.Members[i].UpdatedAt = time.Now().Unix()
				if err := m.saveLocked(); err != nil {
					return voiceprintMember{}, err
				}
				return m.cfg.Members[i], nil
			}
		}
		return voiceprintMember{}, errors.New("未找到该声纹成员")
	}
	if name == "" {
		return voiceprintMember{}, errors.New("请输入成员姓名")
	}
	if len(m.cfg.Members) >= maxVoiceprintMembers {
		return voiceprintMember{}, fmt.Errorf("最多支持 %d 位声纹成员", maxVoiceprintMembers)
	}
	allow := true
	if allowChat != nil {
		allow = *allowChat
	}
	mem := voiceprintMember{
		ID:        randomID()[:12],
		Name:      name,
		Note:      note,
		AllowChat: allow,
		UpdatedAt: time.Now().Unix(),
	}
	m.cfg.Members = append(m.cfg.Members, mem)
	if err := m.saveLocked(); err != nil {
		m.cfg.Members = m.cfg.Members[:len(m.cfg.Members)-1]
		return voiceprintMember{}, err
	}
	return mem, nil
}

func (m *voiceprintManager) deleteMember(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	idx := -1
	for i, mem := range m.cfg.Members {
		if mem.ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return errors.New("未找到该声纹成员")
	}
	old := slices.Clone(m.cfg.Members)
	m.cfg.Members = slices.Delete(m.cfg.Members, idx, idx+1)
	if err := m.saveLocked(); err != nil {
		m.cfg.Members = old
		return err
	}
	return nil
}

var voiceprintEnrollPrompts = [maxVoiceprintSamples]string{
	"请用自然语速说一次唤醒词（如「你好小智」）",
	"请再说一次唤醒词（可略微改变距离或语调）",
	"请自然朗读：「今天天气怎么样，帮我查一下」",
	"请自然朗读：「把客厅的灯光调暗一点吧」",
	"请自然朗读：「明天早上七点半叫我起床」",
}

var voiceprintEnrollSpokenPrompts = [maxVoiceprintSamples]string{
	"第一句，请用自然语速说一次唤醒词。",
	"第二句，请稍微换个角度，再说一次唤醒词。",
	"第三句，请跟我说：今天天气怎么样，帮我查一下。",
	"第四句，请跟我说：把客厅的灯光调暗一点吧。",
	"最后一句，请跟我说：明天早上七点半叫我起床。",
}

func speakEnrollmentGuide(ctx context.Context, text string) {
	text = strings.TrimSpace(text)
	if text == "" {
		return
	}
	cfg := aiAssistant.configCopy()
	var tts streamingTTS
	var player audioOutput
	var err error
	ttsCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()

	if cfg.Provider == assistantProviderCustom && strings.TrimSpace(cfg.Custom.TTSBaseURL) != "" {
		player = newAudioPlayerFunc(customPlayerFormat(cfg.Custom))
		tts, err = newCustomStreamingTTS(ttsCtx, cfg.Custom, player)
	} else if strings.TrimSpace(cfg.Bailian.APIKey) != "" {
		player = newAudioPlayerFunc("pcm24k")
		tts, err = dialBailianTTS(ttsCtx, cfg, player)
	} else if strings.TrimSpace(cfg.DeepSeek.APIKey) != "" {
		player = newAudioPlayerFunc("pcm24k")
		tts, err = dialDeepSeekTTS(ttsCtx, cfg, player)
	} else {
		err = errors.New("no cloud tts configured")
	}

	if err == nil && tts != nil {
		serr := tts.SendText(ttsCtx, text)
		if serr == nil {
			serr = tts.Finish(ttsCtx)
		}
		tts.Close()
		if serr == nil {
			_ = player.Finish(ttsCtx)
		} else {
			player.Abort()
		}
		// Allow speaker acoustic tail to decay before opening mic capture.
		select {
		case <-ctx.Done():
		case <-time.After(380 * time.Millisecond):
		}
		return
	}
	if player != nil {
		player.Abort()
	}
	playCMCCPrompt(cmccVolumePrompt)
	select {
	case <-ctx.Done():
	case <-time.After(320 * time.Millisecond):
	}
}

func transcribeSpokenName(ctx context.Context, pcm []byte) string {
	if len(pcm) < 6400 {
		return ""
	}
	cfg := aiAssistant.configCopy()
	asrCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()

	if cfg.Provider == assistantProviderCustom && strings.TrimSpace(cfg.Custom.ASRBaseURL) != "" {
		if heard, err := customTranscribeWAV(asrCtx, cfg.Custom, encodePCM16WAV(pcm, 16000)); err == nil {
			return cleanSpokenMemberName(heard)
		}
	}
	if strings.TrimSpace(cfg.Bailian.APIKey) != "" {
		asr, err := dialBailianASR(asrCtx, cfg)
		if err == nil {
			defer asr.Close()
			for off := 0; off < len(pcm); off += 3200 {
				end := min(len(pcm), off+3200)
				if asr.SendPCM(asrCtx, pcm[off:end]) != nil {
					break
				}
			}
			_ = asr.Finish()
			var best string
			for {
				select {
				case ev, ok := <-asr.events:
					if !ok {
						return cleanSpokenMemberName(best)
					}
					if ev.Err != nil {
						return cleanSpokenMemberName(best)
					}
					if strings.TrimSpace(ev.Text) != "" {
						best = ev.Text
					}
					if ev.SentenceEnd && best != "" {
						return cleanSpokenMemberName(best)
					}
				case <-asrCtx.Done():
					return cleanSpokenMemberName(best)
				}
			}
		}
	}
	if strings.TrimSpace(cfg.DeepSeek.APIKey) != "" {
		if heard, err := deepseekTranscribeWAV(asrCtx, cfg, encodePCM16WAV(pcm, 16000)); err == nil {
			return cleanSpokenMemberName(heard)
		}
	}
	return ""
}

func cleanSpokenMemberName(raw string) string {
	s := strings.TrimSpace(raw)
	s = strings.Trim(s, " \t\r\n。，！？、.,!?:;\"'「」【】（）()")
	prefixes := []string{
		"你好", "您好", "请叫我", "你可以叫我", "以后叫我", "大家叫我",
		"我的名字叫", "我的名字是", "名字叫", "名字是", "称呼我为", "称呼我",
		"我叫", "叫我", "我是", "叫",
	}
	changed := true
	for changed {
		changed = false
		for _, p := range prefixes {
			if strings.HasPrefix(s, p) {
				s = strings.TrimSpace(strings.TrimPrefix(s, p))
				s = strings.Trim(s, " \t\r\n。，！？、.,!?:;\"'「」【】（）()")
				changed = true
			}
		}
	}
	s = strings.TrimSuffix(s, "吧")
	s = strings.TrimSuffix(s, "啊")
	s = strings.TrimSuffix(s, "呀")
	s = strings.TrimSpace(s)
	if s == "" || s == "嗯" || s == "哦" || s == "好" {
		return ""
	}
	if utf8.RuneCountInString(s) > 12 {
		runes := []rune(s)
		s = string(runes[:12])
	}
	return s
}

func (m *voiceprintManager) nextAutoMemberName() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	used := map[string]bool{}
	for _, mem := range m.cfg.Members {
		used[mem.Name] = true
	}
	for i := len(m.cfg.Members) + 1; i <= maxVoiceprintMembers+16; i++ {
		cand := "成员" + strconv.Itoa(i)
		if !used[cand] {
			return cand
		}
	}
	return "新成员"
}

func (m *voiceprintManager) cancelEnroll() {
	m.mu.Lock()
	cx := m.enrollCx
	m.enrollCx = nil
	m.enroll.Active = false
	m.enroll.Listening = false
	m.mu.Unlock()
	if cx != nil {
		cx()
	}
}

func (m *voiceprintManager) cancelEnrollWithVoice() {
	m.cancelEnroll()
	go func() {
		bgCtx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		speakEnrollmentGuide(bgCtx, "已停止声纹注册。")
	}()
}

func (m *voiceprintManager) startButtonGuidedEnroll() error {
	aiAssistant.stopSession("voiceprint-enroll")
	if err := m.ensureModelLoaded(); err != nil {
		go func() {
			bgCtx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			defer cancel()
			speakEnrollmentGuide(bgCtx, "未检测到声纹模型，请先在网页端上传声纹模型。")
		}()
		return err
	}
	m.mu.Lock()
	memberCount := len(m.cfg.Members)
	m.mu.Unlock()
	if memberCount >= maxVoiceprintMembers {
		go func() {
			bgCtx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			defer cancel()
			speakEnrollmentGuide(bgCtx, "声纹成员数量已达上限，请先在网页端删除部分成员。")
		}()
		return fmt.Errorf("最多支持 %d 位声纹成员", maxVoiceprintMembers)
	}

	m.cancelTest()
	m.cancelEnroll()

	ctx, cancel := context.WithCancel(context.Background())
	m.mu.Lock()
	m.enrollCx = cancel
	m.enroll = voiceprintEnrollStatus{
		Active:  true,
		Name:    "新成员",
		Step:    0,
		Total:   maxVoiceprintSamples,
		Prompt:  "请问怎么称呼您？",
		Message: "按键声纹注册已启动，正在询问姓名（短按播放键可随时停止）...",
	}
	m.mu.Unlock()

	go m.runButtonGuidedEnrollLoop(ctx)
	return nil
}

func (m *voiceprintManager) runButtonGuidedEnrollLoop(ctx context.Context) {
	var createdID string
	completed := false
	defer func() {
		if createdID != "" && !completed {
			_ = m.deleteMember(createdID)
		}
		m.mu.Lock()
		m.enroll.Active = false
		m.enroll.Listening = false
		m.enrollCx = nil
		m.mu.Unlock()
	}()

	// Step 0: Voice-guided name prompt.
	speakEnrollmentGuide(ctx, "欢迎注册新声纹，请问怎么称呼您？如需取消，随时短按播放键。")
	if ctx.Err() != nil {
		return
	}
	m.mu.Lock()
	m.enroll.Prompt = "请问怎么称呼您？"
	m.enroll.Message = "等待说出您的姓名..."
	m.mu.Unlock()

	memberName := ""
	namePCM, nameErr := captureOneSpeechFromPCM(ctx, 12*time.Second, 4*time.Second, func() {
		m.mu.Lock()
		m.enroll.Listening = true
		m.enroll.Message = "正在听取您的姓名..."
		m.mu.Unlock()
	})
	if ctx.Err() != nil {
		return
	}
	m.mu.Lock()
	m.enroll.Listening = false
	m.mu.Unlock()
	if nameErr == nil && len(namePCM) >= 6400 {
		m.mu.Lock()
		m.enroll.Message = "正在识别姓名..."
		m.mu.Unlock()
		memberName = transcribeSpokenName(ctx, namePCM)
	}
	if ctx.Err() != nil {
		return
	}
	if memberName == "" {
		memberName = m.nextAutoMemberName()
	}

	allow := true
	mem, err := m.upsertMember("", memberName, "", &allow)
	if err != nil {
		m.mu.Lock()
		m.enroll.Error = err.Error()
		m.mu.Unlock()
		return
	}
	createdID = mem.ID
	m.mu.Lock()
	m.enroll.MemberID = mem.ID
	m.enroll.Name = mem.Name
	m.enroll.Message = fmt.Sprintf("已创建成员「%s」，开始录入 5 句声纹...", mem.Name)
	m.mu.Unlock()

	speakEnrollmentGuide(ctx, fmt.Sprintf("好的，为您创建成员%s。接下来请按提示说五句话。", mem.Name))
	if ctx.Err() != nil {
		return
	}

	collected := make([][]float32, 0, maxVoiceprintSamples)
	for len(collected) < maxVoiceprintSamples {
		step := len(collected)
		m.mu.Lock()
		m.enroll.Step = step
		m.enroll.Listening = false
		m.enroll.Prompt = voiceprintEnrollPrompts[step]
		m.enroll.Message = fmt.Sprintf("第 %d/%d 句：语音引导中...", step+1, maxVoiceprintSamples)
		m.enroll.Error = ""
		m.mu.Unlock()

		speakEnrollmentGuide(ctx, voiceprintEnrollSpokenPrompts[step])
		if ctx.Err() != nil {
			return
		}

		m.mu.Lock()
		m.enroll.Message = fmt.Sprintf("第 %d/%d 句：等待您说话...", step+1, maxVoiceprintSamples)
		m.mu.Unlock()

		pcm, err := captureEnrollUtterance(ctx, step < 2, 25*time.Second, 5*time.Second, func() {
			m.mu.Lock()
			m.enroll.Listening = true
			m.enroll.Message = fmt.Sprintf("第 %d/%d 句：正在收音...", step+1, maxVoiceprintSamples)
			m.mu.Unlock()
		})
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			m.mu.Lock()
			m.enroll.Error = err.Error()
			m.mu.Unlock()
			speakEnrollmentGuide(ctx, "等待说话超时，已退出声纹注册。")
			return
		}
		if len(pcm) < 16000*2*6/10 {
			m.mu.Lock()
			m.enroll.Listening = false
			m.enroll.Message = "语音太短，请自然多说一点，重试本句..."
			m.mu.Unlock()
			speakEnrollmentGuide(ctx, "刚才声音太短，请再说一次。")
			continue
		}

		m.mu.Lock()
		m.enroll.Listening = false
		m.enroll.Message = "正在提取声纹特征..."
		m.mu.Unlock()

		emb, _, err := m.computeEmbedding(pcm)
		if err != nil {
			m.mu.Lock()
			m.enroll.Error = err.Error()
			m.mu.Unlock()
			speakEnrollmentGuide(ctx, "声纹特征提取失败，请稍后重试。")
			return
		}
		if len(collected) > 0 {
			curMean := meanVec32(collected)
			if sim := cosineSim32(emb, curMean); sim < 0.32 {
				m.mu.Lock()
				m.enroll.Message = fmt.Sprintf("本句声纹与前几句差异较大 (%.2f)，请由同一人重试本句", sim)
				m.mu.Unlock()
				speakEnrollmentGuide(ctx, "这句声音和前面差异较大，请由同一人重说。")
				continue
			}
		}
		collected = append(collected, emb)
		if len(collected) < maxVoiceprintSamples {
			m.mu.Lock()
			m.enroll.Step = len(collected)
			m.enroll.Message = fmt.Sprintf("已采集 %d/%d 句，准备下一句...", len(collected), maxVoiceprintSamples)
			m.mu.Unlock()
			playCMCCPrompt(cmccVolumePrompt)
			select {
			case <-ctx.Done():
				return
			case <-time.After(450 * time.Millisecond):
			}
		}
	}

	mean := meanVec32(collected)
	m.mu.Lock()
	saved := false
	for i := range m.cfg.Members {
		if m.cfg.Members[i].ID == createdID {
			m.cfg.Members[i].Samples = collected
			m.cfg.Members[i].Mean = mean
			m.cfg.Members[i].UpdatedAt = time.Now().Unix()
			saved = true
			break
		}
	}
	var saveErr error
	if saved {
		saveErr = m.saveLocked()
	} else {
		saveErr = errors.New("成员已被删除")
	}
	if saveErr != nil {
		m.enroll.Error = saveErr.Error()
	} else {
		completed = true
		m.enroll.Step = maxVoiceprintSamples
		m.enroll.Done = true
		m.enroll.Message = fmt.Sprintf("成员「%s」声纹录入完成（5/5）！", mem.Name)
	}
	m.mu.Unlock()
	if saveErr == nil {
		speakEnrollmentGuide(ctx, fmt.Sprintf("成员%s声纹注册完成，欢迎使用。", mem.Name))
	}
}

func (m *voiceprintManager) cancelTest() {
	m.mu.Lock()
	cx := m.testCx
	m.testCx = nil
	m.test.Active = false
	m.test.Listening = false
	m.mu.Unlock()
	if cx != nil {
		cx()
	}
}

// adaptiveVADThresholds returns (startDbfs, stopDbfs) derived from the live
// noise floor on /run/cmcc-sherpa-wake/pcm.sock. That stream is already WebRTC
// noise-suppressed (~ -72 dBFS quiet floor, ~ -48 to -40 dBFS normal far-field
// speech), so a fixed -34 dBFS gate misses normal speech at 1-3 m.
func adaptiveVADThresholds(noiseFloorDbfs float64) (startDbfs, stopDbfs float64) {
	if noiseFloorDbfs < -85.0 {
		noiseFloorDbfs = -85.0
	}
	if noiseFloorDbfs > -42.0 {
		noiseFloorDbfs = -42.0
	}
	startDbfs = noiseFloorDbfs + 12.0
	if startDbfs < -54.0 {
		startDbfs = -54.0
	}
	if startDbfs > -34.0 {
		startDbfs = -34.0
	}
	stopDbfs = startDbfs - 3.0
	return startDbfs, stopDbfs
}

// captureOneSpeechFromPCM opens an independent tap on /run/cmcc-sherpa-wake/pcm.sock
// and records one natural speech utterance using adaptive noise-floor RMS VAD.
func captureOneSpeechFromPCM(ctx context.Context, maxWait, maxDur time.Duration, onSpeechStart func()) ([]byte, error) {
	conn, err := net.DialTimeout("unix", pcmTapSockPath, 2*time.Second)
	if err != nil {
		return nil, errors.New("无法连接语音流 (sherpa-wake pcm.sock)")
	}
	defer conn.Close()
	go func() {
		<-ctx.Done()
		_ = conn.Close()
	}()

	reader := bufio.NewReaderSize(conn, 8192)
	frame := make([]byte, pcmFrameBytes)
	const minSpeechFrames = 5   // ~80 ms
	const maxSilenceFrames = 38 // ~608 ms

	noiseFloor := -68.0
	framesSeen := 0
	preRoll := make([][]byte, 0, 25)
	var buf bytes.Buffer
	recording := false
	speechRun := 0
	silenceRun := 0
	waitDeadline := time.Now().Add(maxWait)
	var durDeadline time.Time

	for {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		_ = conn.SetReadDeadline(time.Now().Add(500 * time.Millisecond))
		if _, err := io.ReadFull(reader, frame); err != nil {
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				if !recording && time.Now().After(waitDeadline) {
					return nil, errors.New("等待说话超时")
				}
				if recording && time.Now().After(durDeadline) {
					return buf.Bytes(), nil
				}
				continue
			}
			return nil, err
		}
		dbfs := frameRMSDbfs(frame)
		framesSeen++
		startThresh, stopThresh := adaptiveVADThresholds(noiseFloor)
		if !recording {
			if time.Now().After(waitDeadline) {
				return nil, errors.New("等待说话超时")
			}
			// Track ambient floor on non-speech frames; adapt faster during initial 250 ms.
			if dbfs < startThresh-2.0 {
				alpha := 0.04
				if framesSeen <= 15 {
					alpha = 0.25
				}
				noiseFloor += alpha * (dbfs - noiseFloor)
				startThresh, stopThresh = adaptiveVADThresholds(noiseFloor)
			} else if framesSeen <= 15 && dbfs < noiseFloor {
				noiseFloor = dbfs
				startThresh, stopThresh = adaptiveVADThresholds(noiseFloor)
			}
			cp := append([]byte(nil), frame...)
			preRoll = append(preRoll, cp)
			if len(preRoll) > 25 {
				preRoll = preRoll[len(preRoll)-25:]
			}
			if dbfs >= startThresh {
				speechRun++
				if speechRun >= minSpeechFrames {
					recording = true
					durDeadline = time.Now().Add(maxDur)
					if onSpeechStart != nil {
						onSpeechStart()
					}
					for _, f := range preRoll {
						buf.Write(f)
					}
					silenceRun = 0
				}
			} else {
				speechRun = 0
			}
			continue
		}
		buf.Write(frame)
		if dbfs >= stopThresh {
			silenceRun = 0
		} else {
			silenceRun++
		}
		if silenceRun >= maxSilenceFrames || time.Now().After(durDeadline) {
			return buf.Bytes(), nil
		}
	}
}

// captureEnrollUtterance listens for one enrollment utterance. When wakeShortcut
// is true (the wake-word prompt steps), either a new sherpa-wake match snapshot
// or adaptive PCM VAD completes the step—whichever fires cleanly first.
func captureEnrollUtterance(ctx context.Context, wakeShortcut bool, maxWait, maxDur time.Duration, onSpeechStart func()) ([]byte, error) {
	if !wakeShortcut {
		return captureOneSpeechFromPCM(ctx, maxWait, maxDur, onSpeechStart)
	}
	var baseSeq uint64
	if st := readDaemonStatus(); st != nil {
		baseSeq = st.MatchSeq
	}
	stepCtx, stepCancel := context.WithCancel(ctx)
	defer stepCancel()

	type res struct {
		pcm []byte
		err error
	}
	vadCh := make(chan res, 1)
	wakeCh := make(chan []byte, 1)

	go func() {
		pcm, err := captureOneSpeechFromPCM(stepCtx, maxWait, maxDur, onSpeechStart)
		vadCh <- res{pcm: pcm, err: err}
	}()

	go func() {
		ticker := time.NewTicker(60 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-stepCtx.Done():
				return
			case <-ticker.C:
				st := readDaemonStatus()
				if st == nil || st.MatchSeq <= baseSeq {
					continue
				}
				baseSeq = st.MatchSeq
				if onSpeechStart != nil {
					onSpeechStart()
				}
				_, pcm, err := svLastWakePCM()
				if err == nil && len(pcm) >= 16000*2*6/10 {
					select {
					case wakeCh <- pcm:
					default:
					}
					return
				}
			}
		}
	}()

	select {
	case pcm := <-wakeCh:
		stepCancel()
		return pcm, nil
	case r := <-vadCh:
		stepCancel()
		return r.pcm, r.err
	case <-ctx.Done():
		stepCancel()
		return nil, ctx.Err()
	}
}

func (m *voiceprintManager) startEnroll(memberID string) error {
	if err := m.ensureModelLoaded(); err != nil {
		return err
	}
	m.cancelTest()
	m.cancelEnroll()

	m.mu.Lock()
	var target *voiceprintMember
	for i := range m.cfg.Members {
		if m.cfg.Members[i].ID == memberID {
			target = &m.cfg.Members[i]
			break
		}
	}
	if target == nil {
		m.mu.Unlock()
		return errors.New("未找到该声纹成员")
	}
	name := target.Name
	ctx, cancel := context.WithCancel(context.Background())
	m.enrollCx = cancel
	m.enroll = voiceprintEnrollStatus{
		Active:  true,
		MemberID: memberID,
		Name:    name,
		Step:    0,
		Total:   maxVoiceprintSamples,
		Prompt:  voiceprintEnrollPrompts[0],
		Message: "准备就绪，请开始说话",
	}
	m.mu.Unlock()

	go m.runEnrollLoop(ctx, memberID, name)
	return nil
}

func (m *voiceprintManager) runEnrollLoop(ctx context.Context, memberID, name string) {
	defer func() {
		m.mu.Lock()
		m.enroll.Active = false
		m.enroll.Listening = false
		m.enrollCx = nil
		m.mu.Unlock()
	}()

	collected := make([][]float32, 0, maxVoiceprintSamples)
	for len(collected) < maxVoiceprintSamples {
		step := len(collected)
		m.mu.Lock()
		m.enroll.Step = step
		m.enroll.Listening = false
		m.enroll.Prompt = voiceprintEnrollPrompts[step]
		m.enroll.Message = fmt.Sprintf("第 %d/%d 句：等待您说话...", step+1, maxVoiceprintSamples)
		m.enroll.Error = ""
		m.mu.Unlock()

		pcm, err := captureEnrollUtterance(ctx, step < 2, 25*time.Second, 5*time.Second, func() {
			m.mu.Lock()
			m.enroll.Listening = true
			m.enroll.Message = fmt.Sprintf("第 %d/%d 句：正在收音...", step+1, maxVoiceprintSamples)
			m.mu.Unlock()
		})
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			m.mu.Lock()
			m.enroll.Error = err.Error()
			m.mu.Unlock()
			return
		}
		if len(pcm) < 16000*2*6/10 { // < 0.6s
			m.mu.Lock()
			m.enroll.Message = "语音太短，请自然多说一点，重试本句..."
			m.mu.Unlock()
			time.Sleep(500 * time.Millisecond)
			continue
		}

		m.mu.Lock()
		m.enroll.Listening = false
		m.enroll.Message = "正在提取声纹特征..."
		m.mu.Unlock()

		emb, _, err := m.computeEmbedding(pcm)
		if err != nil {
			m.mu.Lock()
			m.enroll.Error = err.Error()
			m.mu.Unlock()
			return
		}
		// Consistency guard: reject accidental bystander interference during enrollment.
		if len(collected) > 0 {
			curMean := meanVec32(collected)
			if sim := cosineSim32(emb, curMean); sim < 0.32 {
				m.mu.Lock()
				m.enroll.Message = fmt.Sprintf("本句声纹与前几句差异较大 (%.2f)，请由同一人重试本句", sim)
				m.mu.Unlock()
				time.Sleep(800 * time.Millisecond)
				continue
			}
		}
		collected = append(collected, emb)
		playCMCCPrompt(cmccVolumePrompt)
		if len(collected) < maxVoiceprintSamples {
			m.mu.Lock()
			m.enroll.Step = len(collected)
			m.enroll.Message = fmt.Sprintf("已采集 %d/%d 句，准备下一句...", len(collected), maxVoiceprintSamples)
			m.mu.Unlock()
			select {
			case <-ctx.Done():
				return
			case <-time.After(900 * time.Millisecond):
			}
		}
	}

	mean := meanVec32(collected)
	m.mu.Lock()
	saved := false
	for i := range m.cfg.Members {
		if m.cfg.Members[i].ID == memberID {
			m.cfg.Members[i].Samples = collected
			m.cfg.Members[i].Mean = mean
			m.cfg.Members[i].UpdatedAt = time.Now().Unix()
			saved = true
			break
		}
	}
	var saveErr error
	if saved {
		saveErr = m.saveLocked()
	} else {
		saveErr = errors.New("成员已被删除")
	}
	if saveErr != nil {
		m.enroll.Error = saveErr.Error()
	} else {
		m.enroll.Step = maxVoiceprintSamples
		m.enroll.Done = true
		m.enroll.Message = fmt.Sprintf("成员「%s」声纹录入完成（5/5）！", name)
	}
	m.mu.Unlock()
	if saveErr == nil {
		playCMCCPrompt(cmccWakePrompt)
	}
}

func (m *voiceprintManager) startLiveTest() error {
	if err := m.ensureModelLoaded(); err != nil {
		return err
	}
	m.cancelEnroll()
	m.cancelTest()

	ctx, cancel := context.WithCancel(context.Background())
	m.mu.Lock()
	m.testCx = cancel
	m.test = voiceprintTestStatus{
		Active:  true,
		Message: "请说一句话（约 1–3 秒），测试当前声纹识别分数...",
	}
	m.mu.Unlock()

	go func() {
		defer func() {
			m.mu.Lock()
			m.test.Active = false
			m.test.Listening = false
			m.testCx = nil
			m.mu.Unlock()
		}()
		pcm, err := captureOneSpeechFromPCM(ctx, 15*time.Second, 4*time.Second, func() {
			m.mu.Lock()
			m.test.Listening = true
			m.test.Message = "正在收音..."
			m.mu.Unlock()
		})
		if err != nil {
			if ctx.Err() == nil {
				m.mu.Lock()
				m.test.Error = err.Error()
				m.mu.Unlock()
			}
			return
		}
		emb, ms, err := m.computeEmbedding(pcm)
		if err != nil {
			m.mu.Lock()
			m.test.Error = err.Error()
			m.mu.Unlock()
			return
		}
		// Evaluate even if master Enabled toggle is currently off so user can test before turning gate on.
		cfg := m.configSnapshot()
		var v voiceprintVerdict
		if cfg.Enabled {
			v = m.evaluateEmbedding(emb, 2, ms, "test", false)
		} else {
			// Temporarily score against enrolled members for preview.
			m.mu.Lock()
			m.cfg.Enabled = true
			m.mu.Unlock()
			v = m.evaluateEmbedding(emb, 2, ms, "test", false)
			m.mu.Lock()
			m.cfg.Enabled = false
			m.mu.Unlock()
		}
		m.mu.Lock()
		m.test.Result = &v
		if v.Matched {
			m.test.Message = fmt.Sprintf("识别为「%s」（相似度 %.3f，耗时 %d ms）", v.MemberName, v.Score, v.LatencyMs)
		} else {
			m.test.Message = fmt.Sprintf("未匹配已录入成员（最高分 %.3f，耗时 %d ms）", v.Score, v.LatencyMs)
		}
		m.mu.Unlock()
	}()
	return nil
}

// --- HTTP Routes ---

func s1VoiceprintGetRoute(w http.ResponseWriter, r *http.Request) {
	reply(w, 200, voicePrint.payload())
}

func s1VoiceprintActionRoute(w http.ResponseWriter, r *http.Request) {
	if model != "CMCC-S1" {
		fail(w, 404, "voiceprint unavailable")
		return
	}
	if !strings.HasPrefix(strings.ToLower(r.Header.Get("Content-Type")), "application/json") {
		fail(w, 415, "JSON required")
		return
	}
	var req struct {
		Action               string  `json:"action"`
		ID                   string  `json:"id"`
		Name                 string  `json:"name"`
		Note                 string  `json:"note"`
		AllowChat            *bool   `json:"allowChat"`
		Enabled              *bool   `json:"enabled"`
		AllowUnknown         *bool   `json:"allowUnknown"`
		InjectSpeakerContext *bool   `json:"injectSpeakerContext"`
		Sensitivity          *string `json:"sensitivity"`
		RejectAction         *string `json:"rejectAction"`
		BypassButton         *bool   `json:"bypassButton"`
		Threads              *int    `json:"threads"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&req); err != nil {
		fail(w, 400, "invalid JSON")
		return
	}
	var err error
	switch req.Action {
	case "config":
		err = voicePrint.updateConfig(voiceprintConfigPatch{
			Enabled:              req.Enabled,
			AllowUnknown:         req.AllowUnknown,
			InjectSpeakerContext: req.InjectSpeakerContext,
			Sensitivity:          req.Sensitivity,
			RejectAction:         req.RejectAction,
			BypassButton:         req.BypassButton,
			Threads:              req.Threads,
		})
	case "member-save":
		_, err = voicePrint.upsertMember(req.ID, req.Name, req.Note, req.AllowChat)
	case "member-delete":
		err = voicePrint.deleteMember(req.ID)
	case "enroll-start":
		err = voicePrint.startEnroll(req.ID)
	case "enroll-cancel":
		voicePrint.cancelEnroll()
	case "test-start":
		err = voicePrint.startLiveTest()
	case "test-cancel":
		voicePrint.cancelTest()
	default:
		fail(w, 400, "unknown voiceprint action")
		return
	}
	if err != nil {
		fail(w, 400, err.Error())
		return
	}
	reply(w, 200, voicePrint.payload())
}

func s1VoiceprintModelUploadRoute(w http.ResponseWriter, r *http.Request) {
	if model != "CMCC-S1" {
		fail(w, 404, "voiceprint unavailable")
		return
	}
	const maxModelBytes = 64 << 20
	targetPath := voicePrint.configSnapshot().ModelPath
	if targetPath == "" {
		targetPath = defaultSVModelPath
	}
	if err := os.MkdirAll(filepath.Dir(targetPath), 0755); err != nil {
		fail(w, 500, err.Error())
		return
	}
	tmp, err := os.CreateTemp(filepath.Dir(targetPath), ".sv-model-*.onnx")
	if err != nil {
		fail(w, 500, err.Error())
		return
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)

	n, err := io.Copy(tmp, io.LimitReader(r.Body, maxModelBytes+1))
	closeErr := tmp.Close()
	if err != nil || closeErr != nil {
		fail(w, 500, "模型写入失败，请检查存储空间")
		return
	}
	if n < 1<<20 || n > maxModelBytes {
		fail(w, 400, "模型文件大小异常（需 1–64 MB 的 ONNX 文件）")
		return
	}
	if err := os.Chmod(tmpPath, 0644); err != nil {
		fail(w, 500, err.Error())
		return
	}
	if err := os.Rename(tmpPath, targetPath); err != nil {
		fail(w, 500, err.Error())
		return
	}
	go voicePrint.syncDaemonModel()
	reply(w, 200, voicePrint.payload())
}
