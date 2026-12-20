// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func testSherpaLexicon() *sherpaLexicon {
	toks := map[string]struct{}{}
	for _, t := range []string{
		"n", "ǐ", "h", "ǎo", "x", "iǎo", "zh", "ì", "m", "iáo", "é",
		"l", "ǜ", "üè", "y", "uē", "w", "ēi", "ài",
		"HH", "EY1", "JH", "AA1", "R", "V", "AH0", "S",
	} {
		toks[t] = struct{}{}
	}
	return &sherpaLexicon{
		tokens: toks,
		pinyin: map[rune]string{
			'你': "nǐ",
			'好': "hǎo",
			'小': "xiǎo",
			'智': "zhì",
			'和': "hé",
			'苗': "miáo",
			'绿': "lǜ",
			'略': "lüè",
			'约': "yuē",
			'微': "wēi",
			'爱': "ài",
		},
		enPhone: map[string][]string{
			"HEY":    {"HH", "EY1"},
			"JARVIS": {"JH", "AA1", "R", "V", "AH0", "S"},
		},
	}
}

func TestCompileWakeKeywords(t *testing.T) {
	lex := testSherpaLexicon()
	compiled, labels, err := compileWakeKeywords("你好小智\nHey Jarvis :2.0 #0.35\n略约微\n# comment\nh é m iáo @和苗和苗\n", 1.5, 0.25, 1, lex)
	if err != nil {
		t.Fatalf("compileWakeKeywords error: %v", err)
	}
	if len(labels) != 4 {
		t.Fatalf("expected 4 labels, got %d (%v)", len(labels), labels)
	}
	for _, want := range []string{
		"# score=1.500",
		"# threshold=0.250",
		"# threads=1",
		"n ǐ h ǎo x iǎo zh ì @你好小智",
		"HH EY1 JH AA1 R V AH0 S :2.0 #0.35 @Hey_Jarvis",
		"l üè y uē w ēi @略约微",
		"h é m iáo @和苗和苗",
	} {
		if !strings.Contains(compiled, want) {
			t.Fatalf("compiled output missing %q:\n%s", want, compiled)
		}
	}
}

func TestCompileWakeKeywordsErrors(t *testing.T) {
	lex := testSherpaLexicon()
	if _, _, err := compileWakeKeywords("  \n# only comment\n", 1.5, 0.25, 1, lex); err == nil {
		t.Fatal("expected error for empty keyword list")
	}
	if _, _, err := compileWakeKeywords("badtok @bad", 1.5, 0.25, 1, lex); err == nil {
		t.Fatal("expected error for unknown raw token")
	}
	if _, _, err := compileWakeKeywords("foobar", 1.5, 0.25, 1, lex); err == nil {
		t.Fatal("expected error for unknown English word")
	}
	if _, _, err := compileWakeKeywords("你好小智", 10.0, 0.25, 1, lex); err == nil {
		t.Fatal("expected error for out-of-range boost score 10.0")
	}
	if _, _, err := compileWakeKeywords("你好小智", 1.5, 0.25, 0, lex); err == nil {
		t.Fatal("expected error for out-of-range threads 0")
	}
	if _, _, err := compileWakeKeywords("你好小智", 1.5, 0.25, 5, lex); err == nil {
		t.Fatal("expected error for out-of-range threads 5")
	}
}

func TestSaveAndReloadWakeKeywords(t *testing.T) {
	tmp := t.TempDir()
	modelDir := filepath.Join(tmp, "models")
	if err := os.MkdirAll(modelDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(modelDir, "tokens.txt"), []byte("n 1\nǐ 2\nh 3\nǎo 4\nx 5\niǎo 6\nzh 7\nì 8\nHH 9\nEY1 10\nJH 11\nAA1 12\nR 13\nV 14\nAH0 15\nS 16\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(modelDir, "pinyin.tsv"), []byte("你\tnǐ\n好\thǎo\n小\txiǎo\n智\tzhì\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(modelDir, "en.phone"), []byte("HEY HH EY1\nJARVIS JH AA1 R V AH0 S\nUNUSED AA1\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	origConfig := configDir
	origAvail := storageUnavailable
	origModel := sherpaWakeModelDir
	origPid := sherpaWakePidFile
	origStatus := sherpaWakeStatusFile
	t.Cleanup(func() {
		configDir = origConfig
		storageUnavailable = origAvail
		sherpaWakeModelDir = origModel
		sherpaWakePidFile = origPid
		sherpaWakeStatusFile = origStatus
	})

	configDir = tmp
	storageUnavailable = false
	sherpaWakeModelDir = modelDir
	sherpaWakePidFile = filepath.Join(tmp, "missing.pid")
	sherpaWakeStatusFile = filepath.Join(tmp, "status.json")

	score := 1.8
	thresh := 0.30
	threads := 2
	res, err := saveAndReloadWakeKeywords("你好小智\nHey Jarvis", &score, &thresh, &threads)
	if err != nil {
		t.Fatalf("saveAndReloadWakeKeywords error: %v", err)
	}
	if res["text"] != "你好小智\nHey Jarvis" {
		t.Fatalf("unexpected text: %v", res["text"])
	}
	if res["threads"] != 2 {
		t.Fatalf("unexpected threads: %v", res["threads"])
	}
	txt, err := os.ReadFile(filepath.Join(tmp, wakeKeywordsTxtName))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(txt), "# threads=2") {
		t.Fatalf("missing # threads=2 in wake-keywords.txt:\n%s", txt)
	}
	if !strings.Contains(string(txt), "n ǐ h ǎo x iǎo zh ì @你好小智") {
		t.Fatalf("unexpected wake-keywords.txt:\n%s", txt)
	}
	if !strings.Contains(string(txt), "HH EY1 JH AA1 R V AH0 S @Hey_Jarvis") {
		t.Fatalf("missing English phrase in wake-keywords.txt:\n%s", txt)
	}
}
