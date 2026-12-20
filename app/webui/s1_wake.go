// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"errors"
	"os"
	"strconv"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

const s1WakeFile = "s1-wake.txt"
const s1ModelDir = "/usr/share/cmcc-kws/"

var s1WakeMu sync.Mutex

type s1WakeWord struct {
	Label  string `json:"label"`
	Pinyin string `json:"pinyin"`
}

const s1Initials = "b p m f d t n l g k h j q x zh ch sh r z c s y w"

var s1Vowels = []string{"aāáǎà", "oōóǒò", "eēéěè", "iīíǐì", "uūúǔù", "vǖǘǚǜ"}

// Use a numeric tone per character so polyphonic names don't need a dictionary.
// Only the model's own Mandarin tokens can enter a keyword graph.
func s1Syllable(p string, tokens map[string]bool) (string, bool) {
	if len(p) < 2 || len(p) > 7 || p[len(p)-1] < '1' || p[len(p)-1] > '5' {
		return "", false
	}
	tone := int(p[len(p)-1]-'0') % 5
	p = strings.ToLower(p[:len(p)-1])
	if strings.Trim(p, "abcdefghijklmnopqrstuvwxyz") != "" {
		return "", false
	}
	initial := ""
	for _, i := range strings.Fields(s1Initials) {
		if strings.HasPrefix(p, i) {
			initial = i
		}
	}
	final := strings.TrimPrefix(p, initial)
	// a/e take priority, then ou, otherwise the last vowel (iu, ui).
	pos := strings.IndexAny(final, "ae")
	if pos < 0 {
		pos = strings.Index(final, "ou")
	}
	if pos < 0 {
		pos = strings.LastIndexAny(final, "iouv")
	}
	if pos < 0 {
		return "", false
	}
	for _, row := range s1Vowels {
		if row[0] == final[pos] {
			final = final[:pos] + string([]rune(row)[tone]) + final[pos+1:]
			break
		}
	}
	final = strings.ReplaceAll(final, "v", "ü")
	if !tokens[final] || (initial != "" && !tokens[initial]) {
		return "", false
	}
	return strings.TrimSpace(initial + " " + final), true
}

func compileS1Wake(words []s1WakeWord, vocabulary string) (string, error) {
	if len(words) < 1 || len(words) > 2 {
		return "", errors.New("select one or two wake words")
	}
	tokens := map[string]bool{}
	for _, line := range strings.Split(vocabulary, "\n") {
		field, _, _ := strings.Cut(line, " ")
		tokens[field] = true
	}
	var lines []string
	for _, word := range words {
		syllables := strings.Fields(word.Pinyin)
		if len(syllables) < 3 || len(syllables) > 8 || len(syllables) != utf8.RuneCountInString(word.Label) ||
			strings.IndexFunc(word.Label, func(r rune) bool { return !unicode.Is(unicode.Han, r) }) >= 0 {
			return "", errors.New("use 3-8 Chinese characters with matching pinyin")
		}
		for i, p := range syllables {
			token, ok := s1Syllable(p, tokens)
			if !ok {
				return "", errors.New("unsupported pinyin or tone")
			}
			syllables[i] = token
		}
		sound := strings.Join(syllables, " ")
		if len(lines) > 0 && (strings.HasPrefix(lines[0], sound+" @") || word.Label == words[0].Label) {
			return "", errors.New("duplicate wake word")
		}
		lines = append(lines, sound+" @"+word.Label)
	}
	return strings.Join(lines, "\n"), nil
}

func parseS1Wake(raw string) []s1WakeWord {
	var words []s1WakeWord
	for _, line := range strings.Split(raw, "\n") {
		tokens, label, ok := strings.Cut(line, " @")
		if !ok {
			continue
		}
		var syllables []string
		initial := ""
		for _, part := range strings.Fields(tokens) {
			if strings.Contains(" "+s1Initials+" ", " "+part+" ") {
				initial = part
				continue
			}
			tone := '5'
			base := strings.Map(func(r rune) rune {
				for _, group := range s1Vowels {
					for i, v := range []rune(group) {
						if i > 0 && v == r {
							tone = '0' + rune(i)
							return rune(group[0])
						}
					}
				}
				if r == 'ü' {
					return 'v'
				}
				return r
			}, part)
			syllables = append(syllables, initial+base+string(tone))
			initial = ""
		}
		words = append(words, s1WakeWord{label, strings.Join(syllables, " ")})
	}
	return words
}

func s1ActiveWake() string {
	pid, words, ok := strings.Cut(read("/run/cmcc-kws.active"), "\n")
	n, err := strconv.Atoi(pid)
	if !ok || err != nil || n <= 0 || strconv.Itoa(n) != pid {
		return ""
	}
	path, err := os.Readlink("/proc/" + pid + "/exe")
	if err != nil || path != "/usr/bin/cmcc-kws" {
		return ""
	}
	return words
}

func s1SavedWake() string {
	if saved := read(configDir + "/" + s1WakeFile); saved != "" {
		return saved
	}
	return read(s1ModelDir + "keywords.txt")
}

func setS1Wake(words []s1WakeWord) error {
	s1WakeMu.Lock()
	defer s1WakeMu.Unlock()
	if configDir == runtimeDir || storageUnavailable {
		return errors.New("persistent settings unavailable")
	}
	encoded, err := compileS1Wake(words, read(s1ModelDir+"tokens.txt"))
	if err != nil {
		return err
	}
	if encoded == s1SavedWake() {
		return nil
	}
	return saveSetting(s1WakeFile, []byte(encoded+"\n"))
}
