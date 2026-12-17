// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode"
)

var (
	sherpaWakeDaemonPath  = "/opt/cmcc-sherpa-wake/daemon"
	sherpaWakeModelDir    = "/opt/cmcc-sherpa-wake/models"
	sherpaWakeDefaultFile = "/opt/cmcc-sherpa-wake/default-keywords.txt"
	sherpaWakePidFile     = "/run/cmcc-sherpa-wake.pid"
	sherpaWakeStatusFile  = "/run/cmcc-sherpa-wake/status.json"
)

const (
	wakeKeywordsJSONName = "wake-keywords.json"
	wakeKeywordsTxtName  = "wake-keywords.txt"
	defaultWakeText      = "你好小智\n和苗和苗"
	defaultWakeScore     = 1.5
	defaultWakeThreshold = 0.25
	defaultWakeThreads   = 1
	minWakeThreads       = 1
	maxWakeThreads       = 4
	maxWakeKeywords      = 32
)

type sherpaLexicon struct {
	tokens  map[string]struct{}
	pinyin  map[rune]string
	enPhone map[string][]string
}

type wakeKeywordsConfig struct {
	Text      string   `json:"text"`
	Score     float64  `json:"score"`
	Threshold float64  `json:"threshold"`
	Threads   int      `json:"threads"`
	Compiled  string   `json:"compiled"`
	Labels    []string `json:"labels"`
}

type sherpaDaemonStatus struct {
	Ready        bool    `json:"ready"`
	KeywordsFile string  `json:"keywordsFile"`
	KeywordCount int     `json:"keywordCount"`
	Score        float64 `json:"score"`
	Threshold    float64 `json:"threshold"`
	Threads      int     `json:"threads"`
	Reloads      uint64  `json:"reloads"`
	ReloadedAt   int64   `json:"reloadedAt"`
	LastMatch    string  `json:"lastMatch"`
	LastMatchAt  int64   `json:"lastMatchAt"`
	MatchSeq     uint64  `json:"matchSeq"`
	Error        string  `json:"error"`
}

var pinyinInitials = []string{
	"zh", "ch", "sh",
	"b", "p", "m", "f", "d", "t", "n", "l",
	"g", "k", "h", "j", "q", "x", "r", "z", "c", "s", "y", "w",
}

func sherpaWakeActive() bool {
	return exists(sherpaWakeDaemonPath)
}

func collectNeededWakeSymbols(rawText string) (map[rune]struct{}, map[string]struct{}) {
	needCJK := map[rune]struct{}{}
	needEN := map[string]struct{}{}
	for _, raw := range strings.Split(strings.ReplaceAll(rawText, "\r\n", "\n"), "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") || strings.Contains(line, "@") {
			continue
		}
		fields := strings.Fields(line)
		for len(fields) > 0 {
			if _, _, ok := parseModifier(fields[len(fields)-1]); ok {
				fields = fields[:len(fields)-1]
				continue
			}
			break
		}
		phrase := strings.Join(fields, " ")
		var enBuf strings.Builder
		for _, r := range phrase {
			if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || r == '\'' {
				enBuf.WriteRune(r)
				continue
			}
			if enBuf.Len() > 0 {
				needEN[strings.ToUpper(enBuf.String())] = struct{}{}
				enBuf.Reset()
			}
			if r >= 0x4E00 && r <= 0x9FFF {
				needCJK[r] = struct{}{}
			}
		}
		if enBuf.Len() > 0 {
			needEN[strings.ToUpper(enBuf.String())] = struct{}{}
		}
	}
	return needCJK, needEN
}

func loadSherpaLexiconForInput(modelDir, rawText string) (*sherpaLexicon, error) {
	tokens := map[string]struct{}{}
	tf, err := os.Open(filepath.Join(modelDir, "tokens.txt"))
	if err != nil {
		return nil, fmt.Errorf("open tokens.txt: %w", err)
	}
	sc := bufio.NewScanner(tf)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) > 0 {
			tokens[fields[0]] = struct{}{}
		}
	}
	tf.Close()
	if err := sc.Err(); err != nil {
		return nil, err
	}
	if len(tokens) == 0 {
		return nil, errors.New("empty tokens.txt")
	}

	needCJK, needEN := collectNeededWakeSymbols(rawText)
	pinyin := make(map[rune]string, len(needCJK))
	if len(needCJK) > 0 {
		pf, err := os.Open(filepath.Join(modelDir, "pinyin.tsv"))
		if err != nil {
			return nil, fmt.Errorf("open pinyin.tsv: %w", err)
		}
		psc := bufio.NewScanner(pf)
		for psc.Scan() {
			line := strings.TrimSpace(psc.Text())
			if line == "" {
				continue
			}
			charStr, py, ok := strings.Cut(line, "\t")
			if !ok {
				continue
			}
			runes := []rune(charStr)
			if len(runes) == 1 && py != "" {
				if _, wanted := needCJK[runes[0]]; wanted {
					pinyin[runes[0]] = py
					if len(pinyin) == len(needCJK) {
						break
					}
				}
			}
		}
		pf.Close()
		if err := psc.Err(); err != nil {
			return nil, err
		}
	}

	enPhone := make(map[string][]string, len(needEN))
	if len(needEN) > 0 {
		ef, err := os.Open(filepath.Join(modelDir, "en.phone"))
		if err != nil {
			return nil, fmt.Errorf("open en.phone: %w", err)
		}
		esc := bufio.NewScanner(ef)
		esc.Buffer(make([]byte, 4096), 64*1024)
		for esc.Scan() {
			fields := strings.Fields(esc.Text())
			if len(fields) < 2 {
				continue
			}
			word := strings.ToUpper(fields[0])
			if _, wanted := needEN[word]; wanted {
				phones := make([]string, len(fields)-1)
				copy(phones, fields[1:])
				enPhone[word] = phones
				if len(enPhone) == len(needEN) {
					break
				}
			}
		}
		ef.Close()
		if err := esc.Err(); err != nil {
			return nil, err
		}
	}

	return &sherpaLexicon{tokens: tokens, pinyin: pinyin, enPhone: enPhone}, nil
}

func splitPinyinTokens(py string, tokens map[string]struct{}) ([]string, bool) {
	py = strings.ToLower(strings.TrimSpace(py))
	if py == "" {
		return nil, false
	}
	if _, ok := tokens[py]; ok {
		return []string{py}, true
	}
	for _, ini := range pinyinInitials {
		if !strings.HasPrefix(py, ini) {
			continue
		}
		fin := py[len(ini):]
		if fin == "" {
			continue
		}
		if _, ok := tokens[fin]; ok {
			return []string{ini, fin}, true
		}
		if ini == "y" {
			if _, ok := tokens["i"+fin]; ok {
				return []string{ini, "i" + fin}, true
			}
		}
		if ini == "w" {
			if _, ok := tokens["u"+fin]; ok {
				return []string{ini, "u" + fin}, true
			}
		}
	}
	return nil, false
}

func isWakePunctuation(r rune) bool {
	if unicode.IsSpace(r) {
		return true
	}
	switch r {
	case '-', '_', ',', '.', '!', '?', '，', '。', '！', '？', '、', '·':
		return true
	}
	return false
}

func parseModifier(tok string) (kind byte, val float64, ok bool) {
	if len(tok) < 2 || (tok[0] != ':' && tok[0] != '#') {
		return 0, 0, false
	}
	v, err := strconv.ParseFloat(tok[1:], 64)
	if err != nil {
		return 0, 0, false
	}
	if tok[0] == ':' && v >= 0 && v <= 20 {
		return ':', v, true
	}
	if tok[0] == '#' && v >= 0 && v <= 1 {
		return '#', v, true
	}
	return 0, 0, false
}

func sanitizeWakeLabel(s string) string {
	fields := strings.Fields(s)
	return strings.Join(fields, "_")
}

func compileRawWakeLine(line string, tokens map[string]struct{}) (compiled, label string, err error) {
	left, right, ok := strings.Cut(line, "@")
	if !ok {
		return "", "", errors.New("missing @label")
	}
	label = sanitizeWakeLabel(right)
	if label == "" {
		return "", "", errors.New("empty label after @")
	}
	parts := strings.Fields(left)
	if len(parts) == 0 {
		return "", "", fmt.Errorf("keyword %q has no tokens", label)
	}
	tokCount := 0
	for _, p := range parts {
		if _, _, isMod := parseModifier(p); isMod {
			continue
		}
		if _, exists := tokens[p]; !exists {
			return "", "", fmt.Errorf("unknown token %q in %q", p, label)
		}
		tokCount++
	}
	if tokCount == 0 {
		return "", "", fmt.Errorf("keyword %q has no phoneme tokens", label)
	}
	return strings.Join(parts, " ") + " @" + label, label, nil
}

func compilePhraseWakeLine(line string, lex *sherpaLexicon) (compiled, label string, err error) {
	fields := strings.Fields(line)
	var mods []string
	for len(fields) > 0 {
		last := fields[len(fields)-1]
		if _, _, ok := parseModifier(last); ok {
			mods = append([]string{last}, mods...)
			fields = fields[:len(fields)-1]
			continue
		}
		break
	}
	phrase := strings.Join(fields, " ")
	if phrase == "" {
		return "", "", errors.New("empty wake phrase")
	}
	label = sanitizeWakeLabel(phrase)

	var out []string
	var enBuf strings.Builder
	flushEnglish := func() error {
		if enBuf.Len() == 0 {
			return nil
		}
		word := strings.ToUpper(enBuf.String())
		enBuf.Reset()
		phones, ok := lex.enPhone[word]
		if !ok {
			return fmt.Errorf("unknown English word %q (use @ token syntax for custom pronunciations)", word)
		}
		for _, p := range phones {
			if _, ok := lex.tokens[p]; !ok {
				return fmt.Errorf("token %q for %q is not in tokens.txt", p, word)
			}
			out = append(out, p)
		}
		return nil
	}

	for _, r := range phrase {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || r == '\'' {
			enBuf.WriteRune(r)
			continue
		}
		if err := flushEnglish(); err != nil {
			return "", "", err
		}
		if isWakePunctuation(r) {
			continue
		}
		if r >= 0x4E00 && r <= 0x9FFF {
			py, ok := lex.pinyin[r]
			if !ok {
				return "", "", fmt.Errorf("no pinyin entry for %q", string(r))
			}
			parts, ok := splitPinyinTokens(py, lex.tokens)
			if !ok {
				return "", "", fmt.Errorf("cannot map pinyin %q for %q to model tokens", py, string(r))
			}
			out = append(out, parts...)
			continue
		}
		return "", "", fmt.Errorf("unsupported character %q in %q", string(r), phrase)
	}
	if err := flushEnglish(); err != nil {
		return "", "", err
	}
	if len(out) == 0 {
		return "", "", fmt.Errorf("keyword %q produced no tokens", phrase)
	}
	out = append(out, mods...)
	return strings.Join(out, " ") + " @" + label, label, nil
}

func compileWakeKeywords(rawText string, score, threshold float64, threads int, lex *sherpaLexicon) (string, []string, error) {
	if score < 0.5 || score > 4.0 {
		return "", nil, errors.New("score must be between 0.5 and 4.0")
	}
	if threshold < 0 || threshold > 1 {
		return "", nil, errors.New("threshold must be between 0 and 1")
	}
	if threads < minWakeThreads || threads > maxWakeThreads {
		return "", nil, errors.New("threads must be between 1 and 4")
	}
	var lines []string
	var labels []string
	for _, raw := range strings.Split(strings.ReplaceAll(rawText, "\r\n", "\n"), "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		var compiled, label string
		var err error
		if strings.Contains(line, "@") {
			compiled, label, err = compileRawWakeLine(line, lex.tokens)
		} else {
			compiled, label, err = compilePhraseWakeLine(line, lex)
		}
		if err != nil {
			return "", nil, err
		}
		lines = append(lines, compiled)
		labels = append(labels, label)
		if len(lines) > maxWakeKeywords {
			return "", nil, fmt.Errorf("too many wake words (max %d)", maxWakeKeywords)
		}
	}
	if len(lines) == 0 {
		return "", nil, errors.New("enter at least one wake word")
	}
	header := fmt.Sprintf("# score=%.3f\n# threshold=%.3f\n# threads=%d\n", score, threshold, threads)
	return header + strings.Join(lines, "\n") + "\n", labels, nil
}

func readDaemonStatus() *sherpaDaemonStatus {
	raw, err := os.ReadFile(sherpaWakeStatusFile)
	if err != nil {
		return nil
	}
	var st sherpaDaemonStatus
	if json.Unmarshal(raw, &st) != nil {
		return nil
	}
	return &st
}

func readWakeKeywordsConfig() wakeKeywordsConfig {
	cfg := wakeKeywordsConfig{
		Text:      defaultWakeText,
		Score:     defaultWakeScore,
		Threshold: defaultWakeThreshold,
		Threads:   defaultWakeThreads,
	}
	if b, err := os.ReadFile(filepath.Join(configDir, wakeKeywordsJSONName)); err == nil {
		var saved wakeKeywordsConfig
		if json.Unmarshal(b, &saved) == nil && strings.TrimSpace(saved.Text) != "" {
			if saved.Score >= 0.5 && saved.Score <= 4.0 {
				cfg.Score = saved.Score
			}
			if saved.Threshold >= 0 && saved.Threshold <= 1 {
				cfg.Threshold = saved.Threshold
			}
			if saved.Threads >= minWakeThreads && saved.Threads <= maxWakeThreads {
				cfg.Threads = saved.Threads
			}
			cfg.Text = saved.Text
			cfg.Compiled = saved.Compiled
			cfg.Labels = saved.Labels
			return cfg
		}
	}
	if b, err := os.ReadFile(sherpaWakeDefaultFile); err == nil {
		cfg.Compiled = strings.TrimSpace(string(b))
		for _, line := range strings.Split(cfg.Compiled, "\n") {
			if _, label, ok := strings.Cut(line, "@"); ok {
				if l := sanitizeWakeLabel(label); l != "" {
					cfg.Labels = append(cfg.Labels, l)
				}
			}
		}
	}
	return cfg
}

func sherpaWakePayload() map[string]any {
	cfg := readWakeKeywordsConfig()
	return map[string]any{
		"enabled":   true,
		"text":      cfg.Text,
		"score":     cfg.Score,
		"threshold": cfg.Threshold,
		"threads":   cfg.Threads,
		"compiled":  cfg.Compiled,
		"labels":    cfg.Labels,
		"daemon":    readDaemonStatus(),
	}
}

func signalSherpaWakeReload() {
	pidText := read(sherpaWakePidFile)
	pid, err := strconv.Atoi(pidText)
	if err != nil || pid <= 0 {
		return
	}
	_ = syscall.Kill(pid, syscall.SIGHUP)
}

func saveAndReloadWakeKeywords(text string, score, threshold *float64, threads *int) (map[string]any, error) {
	if storageUnavailable {
		return nil, errors.New("USRDATA settings unavailable")
	}
	lex, err := loadSherpaLexiconForInput(sherpaWakeModelDir, text)
	if err != nil {
		return nil, err
	}
	cur := readWakeKeywordsConfig()
	sc := cur.Score
	if score != nil {
		sc = *score
	}
	th := cur.Threshold
	if threshold != nil {
		th = *threshold
	}
	tr := cur.Threads
	if threads != nil {
		tr = *threads
	}
	compiled, labels, err := compileWakeKeywords(text, sc, th, tr, lex)
	if err != nil {
		return nil, err
	}

	prevDaemon := readDaemonStatus()
	var prevReloads uint64
	if prevDaemon != nil {
		prevReloads = prevDaemon.Reloads
	}

	cfg := wakeKeywordsConfig{
		Text:      strings.TrimSpace(strings.ReplaceAll(text, "\r\n", "\n")),
		Score:     sc,
		Threshold: th,
		Threads:   tr,
		Compiled:  strings.TrimSpace(compiled),
		Labels:    labels,
	}
	meta, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return nil, err
	}
	if err := saveSetting(wakeKeywordsTxtName, []byte(compiled)); err != nil {
		return nil, err
	}
	if err := saveSetting(wakeKeywordsJSONName, append(meta, '\n')); err != nil {
		return nil, err
	}

	signalSherpaWakeReload()
	for i := 0; i < 8; i++ {
		if st := readDaemonStatus(); st != nil && st.Reloads > prevReloads {
			break
		}
		time.Sleep(75 * time.Millisecond)
	}
	return sherpaWakePayload(), nil
}

func s1WakeKeywordsRoute(w http.ResponseWriter, r *http.Request) {
	if !sherpaWakeActive() {
		fail(w, 404, "custom wake keywords unavailable")
		return
	}
	if !strings.HasPrefix(strings.ToLower(r.Header.Get("Content-Type")), "application/json") {
		fail(w, 415, "JSON required")
		return
	}
	var req struct {
		Text      string   `json:"text"`
		Score     *float64 `json:"score"`
		Threshold *float64 `json:"threshold"`
		Threads   *int     `json:"threads"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&req); err != nil {
		fail(w, 400, "invalid JSON")
		return
	}
	res, err := saveAndReloadWakeKeywords(req.Text, req.Score, req.Threshold, req.Threads)
	if err != nil {
		fail(w, 400, err.Error())
		return
	}
	reply(w, 200, res)
}
