// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"encoding/binary"
	"errors"
	"os"
	"strings"
	"sync"
)

const localCommandFile = "s1-local-commands"

func s1CommandsEnabled() bool {
	data, err := os.ReadFile(configDir + "/" + localCommandFile)
	return os.IsNotExist(err) || err == nil && strings.TrimSpace(string(data)) == "1"
}

type localCommandStatus struct {
	Enabled bool   `json:"enabled"`
	Action  string `json:"action,omitempty"`
	Result  string `json:"result,omitempty"`
}

var localVoice struct {
	sync.Mutex
	busy   bool
	action byte
	result string
}

func s1CommandStatus() *localCommandStatus {
	if !rustMixer || model != "CMCC-S1" {
		return nil
	}
	status := &localCommandStatus{Enabled: s1CommandsEnabled()}
	localVoice.Lock()
	defer localVoice.Unlock()
	if localVoice.action != 0 {
		status.Action = string(localVoice.action)
	}
	status.Result = localVoice.result
	return status
}

// V1 packets are private to the credential-checked satellite. Reject delayed
// datagrams and reserve one slot per turn, even if the first action failed.
func s1VoicePacket(data []byte, now, last uint64) (byte, uint64) {
	if len(data) != 11 || data[0] != 'V' || data[1] != '1' || strings.IndexByte("PRSMUDANBC", data[2]) < 0 {
		return 0, last
	}
	at := binary.LittleEndian.Uint64(data[3:])
	if at == 0 || at > now || now-at > 750 || at <= last || last != 0 && at-last < 1800 {
		return 0, last
	}
	return data[2], at
}

// F1 carries a diagnostic only. Lowercase codes never enter the V1 action path.
func s1VoiceFailure(code byte) string {
	switch code {
	case 'N':
		return "unmatched"
	case 'T':
		return "timeout"
	case 'q':
		return "quiet"
	case 'e':
		return "boundary"
	case 'm':
		return "multiple"
	case 'l':
		return "limit"
	case 'r':
		return "reset"
	}
	return ""
}

func queueVoiceAction(action byte) {
	localVoice.Lock()
	if localVoice.busy {
		localVoice.Unlock()
		return
	}
	localVoice.busy = true
	localVoice.Unlock()
	go func() {
		result := runVoiceAction(action)
		localVoice.Lock()
		localVoice.busy = false
		localVoice.action = action
		localVoice.result = result
		localVoice.Unlock()
	}()
}

func voiceAllowed() bool {
	state, _ := cmccSnapshot()
	return !state.MicMuted && s1CommandsEnabled()
}

func runVoiceAction(action byte) string {
	if !voiceAllowed() {
		return "blocked"
	}
	if action == 'B' || action == 'C' {
		// Set the adapter power explicitly. Repetition must not toggle it or
		// open pairing, even if there is no active media source.
		err := setBluetoothPower(action == 'B')
		s1TracePlayback("local-voice", "bluetooth", action, err)
		if err != nil {
			return "failed"
		}
		return "ok"
	}
	if action == 'U' || action == 'D' {
		step := -1
		if action == 'U' {
			step = 1
		}
		if changeCMCCAudio("voice-step", step, nil, volumeOrigin{name: "local-voice"}) != nil {
			return "blocked"
		}
		return "ok"
	}
	local := currentMusic()
	states := map[string]receiver{}
	if local.State != "playing" && local.State != "loading" {
		states = mediaStatus()
	}
	source, cmd, reason := s1VoiceRoute(action, local, states)
	if cmd == "" {
		s1PlaybackHistory.record(volumeOrigin{name: "transport=local-voice command=" + string(action) + " result=" + reason}, 0, 0)
		return reason
	}
	if !voiceAllowed() {
		return "blocked"
	}
	var err error
	if source == "queue" {
		err = controlMusic(cmd, 0)
	} else {
		err = remotePlayback(source, cmd)
	}
	s1TracePlayback("local-voice", source, action, err)
	if err != nil {
		return "failed"
	}
	return "ok"
}

func voicePlayback(action byte, local musicStatus, states map[string]receiver) (string, string) {
	source, cmd, _ := s1VoiceRoute(action, local, states)
	return source, cmd
}

// Never toggle or start another paused source while audio is already active.
// Use one snapshot for both routing and the reason for skipping a request.
func s1VoiceRoute(action byte, local musicStatus, states map[string]receiver) (string, string, string) {
	localCmd := map[byte]string{'P': "pause", 'R': "resume", 'M': "resume", 'S': "stop", 'A': "prev", 'N': "next"}[action]
	remote := map[byte]string{'P': "Pause", 'R': "Play", 'M': "Play", 'S': "Stop", 'A': "Previous", 'N': "Next"}[action]
	target := s1PlaybackTarget(local, states)
	switch {
	case target == 0 || remote == "":
		return "", "", "no-source"
	case target <= 4 && remote == "Play":
		return "", "", "already-playing"
	case target > 4 && action == 'P':
		return "", "", "already-paused"
	}
	name := s1SourcesByID[(target-1)%4+1]
	if name == "queue" {
		return name, localCmd, ""
	}
	if name == "dlna" && (action == 'A' && !states[name].CanPrevious || action == 'N' && !states[name].CanNext) {
		return "", "", "no-source"
	}
	return name, remote, ""
}

func setS1Local(value *int) error {
	if value == nil || (*value != 0 && *value != 1) || configDir == runtimeDir || storageUnavailable {
		return errors.New("invalid local control setting")
	}
	return saveSetting(localCommandFile, []byte{byte('0' + *value), '\n'})
}
