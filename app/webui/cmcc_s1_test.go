package main

import (
	"encoding/binary"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestS1WakeMeter(t *testing.T) {
	now := time.Now()
	packet := make([]byte, 64)
	copy(packet, "WAK1")
	for i, value := range []uint32{1, 1, 1, 3, 32768, 2, 0, 1, 1 << 28, 0, 1 << 26, 0, 1 << 24, 0, 0} {
		binary.LittleEndian.PutUint32(packet[4*(i+1):], value)
	}
	m := decodeS1WakeMeter(packet, now)
	if m == nil || m.Capture != nil || !m.EchoActive || !m.ReferenceActive || m.CaptureGaps != 3 || m.MicPeak != 0 ||
		m.ClippedSamples != 2 || m.ProcessingErrors != 0 || m.DroppedFrames != 1 ||
		math.Abs(m.Reference[0]+6.02) > .01 || math.Abs(m.Reference[1]+90.31) > .01 ||
		math.Abs(m.Primary+12.04) > .01 || len(m.Beams) != 4 || math.Abs(m.Beams[1]+18.06) > .01 {
		t.Fatalf("unexpected meter: %+v", m)
	}
	if m.current(now, true, "idle") == nil || m.current(now.Add(time.Second), true, "idle") != nil ||
		m.current(now, false, "idle") != nil || m.current(now, true, "muted") != nil || m.current(now, true, "offline") != nil {
		t.Fatal("invalid meter lifetime")
	}
	v2 := make([]byte, 92)
	copy(v2, packet)
	copy(v2, "WAK2")
	for i, value := range []uint32{2, 7, 4, 100, 3, 6200, 11200} {
		binary.LittleEndian.PutUint32(v2[64+i*4:], value)
	}
	want := s1WakeCapture{Xruns: 2, PartialReads: 7, Interrupts: 4, Periods: 100, OverBudget: 3, MeanUs: 6200, MaxUs: 11200}
	if updated := decodeS1WakeMeter(v2, now); updated == nil || updated.Capture == nil || *updated.Capture != want ||
		updated.CaptureGaps != m.CaptureGaps || updated.Primary != m.Primary || len(updated.Beams) != 4 {
		t.Fatalf("unexpected WAK2 meter: %+v", updated)
	}
	if decodeS1WakeMeter(v2[:64], now) != nil || decodeS1WakeMeter(v2[:91], now) != nil {
		t.Fatal("truncated WAK2 accepted")
	}
	v3 := make([]byte, 152)
	copy(v3, v2)
	copy(v3, "WAK3")
	for i := 0; i < 5; i++ {
		binary.LittleEndian.PutUint32(v3[92+i*12:], uint32(i+1)*64)
		binary.LittleEndian.PutUint32(v3[96+i*12:], uint32(i+2))
		binary.LittleEndian.PutUint32(v3[100+i*12:], uint32(i))
	}
	current := decodeS1WakeMeter(v3, now)
	if current == nil || current.Capture == nil || *current.Capture != want || len(current.Detectors) != 5 ||
		current.Detectors[0] != (s1WakeDetector{ConfirmedFrames: 64, Hits: 2}) ||
		current.Detectors[4] != (s1WakeDetector{ConfirmedFrames: 320, Hits: 6, SendErrors: 4}) {
		t.Fatalf("unexpected WAK3 meter: %+v", current)
	}
	if decodeS1WakeMeter(v3[:92], now) != nil || decodeS1WakeMeter(v3[:151], now) != nil {
		t.Fatal("truncated WAK3 accepted")
	}
	v4 := append(v3, 1, 0, 0, 0)
	copy(v4, "WAK4")
	spatial := decodeS1WakeMeter(v4, now)
	if spatial == nil || !spatial.SpatialWake || current.SpatialWake || len(spatial.Detectors) != 5 ||
		spatial.Detectors[4] != current.Detectors[4] || decodeS1WakeMeter(v4[:152], now) != nil {
		t.Fatalf("unexpected WAK4 meter: %+v", spatial)
	}
	v4[8] = 0
	if decodeS1WakeMeter(v4, now) != nil {
		t.Fatal("spatial wake accepted without render reference")
	}
	packet[12] = 0
	if len(decodeS1WakeMeter(packet, now).Beams) != 0 {
		t.Fatal("missing array geometry must not report beam levels")
	}
	packet[0] = 0
	if decodeS1WakeMeter(packet, now) != nil || decodeS1WakeMeter(packet[:12], now) != nil {
		t.Fatal("invalid meter packet accepted")
	}
}

func TestS1VolumeStepsRoundTrip(t *testing.T) {
	for step := 0; step <= 12; step++ {
		percent := s1StepPercent(step)
		avrcp := (percent*127 + 50) / 100
		if got := s1VolumeStep((avrcp*100 + 63) / 127); got != step {
			t.Fatalf("step %d → %d%% → AVRCP %d → step %d", step, percent, avrcp, got)
		}
	}
	if s1VolumeStep(1) != 1 || s1VolumeStep(100) != 12 {
		t.Fatal("a positive volume must select one of the twelve audible steps")
	}
}

func TestS1VolumeKeysUseBoundariesBetweenWebPercentages(t *testing.T) {
	for _, test := range []struct {
		percent, down, up int
	}{
		{0, 0, 8},
		{1, 0, 8},
		{33, 25, 42},
		{37, 33, 42},
		{100, 92, 100},
	} {
		if down, up := s1KeyVolume(test.percent, -1), s1KeyVolume(test.percent, 1); down != test.down || up != test.up {
			t.Errorf("%d%% gives %d%% down and %d%% up, want %d%% and %d%%", test.percent, down, up, test.down, test.up)
		}
	}
	if s1VolumeMixer(0) != 0 || s1VolumeMixer(100) != 255 ||
		s1VolumeMixer(33) >= s1VolumeMixer(37) || s1VolumeMixer(37) >= s1VolumeMixer(42) {
		t.Fatal("mixer does not interpolate across the hardware gain points")
	}
}

func TestS1LongPressThresholds(t *testing.T) {
	savedModel := model
	t.Cleanup(func() { model = savedModel })
	for _, board := range []string{"CMCC-S1", "MINI-S1"} {
		model = board
		longMute := uint16(s1KeyMicMute)
		if board == "CMCC-S1" {
			longMute |= s1KeyHoldFlag
		}
		for _, test := range []struct {
			code   uint16
			hold   time.Duration
			action uint16
		}{
			{s1KeyPlayPause, 3500 * time.Millisecond, s1KeyPlayPause | s1KeyHoldFlag},
			{s1KeyPhone, 6 * time.Second, speakerKeyProvision},
			{s1KeyMicMute, 8 * time.Second, longMute},
		} {
			contact := s1KeyContact{best: test.code, held: test.hold - time.Millisecond}
			if got := contact.key(); got != test.code {
				t.Fatalf("key %d below threshold: got %d", test.code, got)
			}
			contact.held = test.hold
			if got := contact.key(); got != test.action {
				t.Fatalf("key %d at threshold: got %d, want %d", test.code, got, test.action)
			}
		}
	}
}

func TestMiniFactoryResetConsumesBothKeysUntilRelease(t *testing.T) {
	for _, order := range [][2]uint16{{s1KeyMicMute, s1KeyPlayPause}, {s1KeyPlayPause, s1KeyMicMute}} {
		first, second := order[0], order[1]
		var keys miniResetKeys
		for _, step := range []struct {
			event    s1KeyEvent
			consumed bool
			bothDown bool
		}{
			{s1KeyEvent{code: first, value: 1}, false, false},
			{s1KeyEvent{code: second, value: 1}, true, true},
			{s1KeyEvent{code: second, value: 2}, false, true},
			{s1KeyEvent{code: s1KeyVolumeUp, value: 1}, false, true},
			{s1KeyEvent{code: first, value: 0}, true, false},
			{s1KeyEvent{code: first, value: 1}, true, true},
			{s1KeyEvent{code: first, value: 0}, true, false},
			{s1KeyEvent{code: second, value: 0}, true, false},
			{s1KeyEvent{code: second, value: 1}, false, false},
			{s1KeyEvent{code: second, value: 0}, false, false},
		} {
			consumed := keys.observe(step.event)
			bothDown := keys.micDown && keys.playDown
			if consumed != step.consumed || bothDown != step.bothDown {
				t.Fatalf("first key %d, event %+v: consumed=%v, bothDown=%v, want %v, %v",
					first, step.event, consumed, bothDown, step.consumed, step.bothDown)
			}
		}
	}
}

func TestS1SoundSettingsMigrateStartupPreference(t *testing.T) {
	for _, test := range []struct {
		data            string
		operation, boot bool
	}{
		{`{"operation": false}`, false, false},
		{`{"operation": false, "startup": true}`, false, true},
		{`{"operation": true, "startup": false}`, true, false},
		{`{}`, true, true},
	} {
		prefs, err := decodeS1SoundSettings([]byte(test.data))
		if err != nil || prefs.Operation != test.operation || prefs.Startup != test.boot || !prefs.Wake {
			t.Errorf("settings %s returned %+v, %v", test.data, prefs, err)
		}
	}
}

func TestS1ProvisionPortalRoutes(t *testing.T) {
	for _, test := range []struct {
		method, url string
		status      int
	}{
		{"GET", "http://connectivitycheck.gstatic.com/generate_204", 302},
		{"GET", "http://192.168.76.1/", 200},
		{"GET", "http://192.168.76.1/setup-wifi", 200},
		{"GET", "http://192.168.76.1/api/state", 404},
		{"POST", "http://192.168.76.1/api/reboot", 404},
		{"POST", "http://192.168.76.1/setup-wifi", 403},
	} {
		recorder := httptest.NewRecorder()
		serveS1Provision(recorder, httptest.NewRequest(test.method, test.url, nil))
		if recorder.Code != test.status {
			t.Errorf("%s %s gave %d, want %d", test.method, test.url, recorder.Code, test.status)
		}
		if test.status == http.StatusFound && recorder.Header().Get("Location") != "http://"+setupAddr+"/" {
			t.Errorf("wrong captive portal redirect: %v", recorder.Header())
		}
	}
	request := httptest.NewRequest("POST", "http://"+setupAddr+"/setup-wifi", strings.NewReader(`{"name":"Wifi","password":"short"}`))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("X-SL1-Request", "1")
	recorder := httptest.NewRecorder()
	serveS1Provision(recorder, request)
	if recorder.Code != http.StatusBadRequest {
		t.Errorf("accepted an invalid Wi-Fi passphrase: %d", recorder.Code)
	}
}

func TestS1WakeLightsFollowBottomOrigin(t *testing.T) {
	cyan := [3]int{0, 52, 64}
	for _, test := range []struct {
		angle float64
		lit   []int
	}{
		{0, []int{5, 6}},
		{15, []int{6}},
		{90, []int{8, 9}},
		{180, []int{11, 0}},
		{270, []int{2, 3}},
	} {
		var want [s1RingLEDs][3]int
		for _, led := range test.lit {
			want[led] = cyan
		}
		if got := s1VoiceLights(cyan, &test.angle); got != want {
			t.Errorf("angle %.0f°: got %v, want %v", test.angle, got, want)
		}
	}
	for i, got := range s1VoiceLights(cyan, nil) {
		if got != cyan {
			t.Errorf("LED %d without a direction: got %v, want %v", i, got, cyan)
		}
	}
}

func TestS1VoiceRingPhysicalPositions(t *testing.T) {
	cyan := [3]int{0, 52, 64}
	for _, test := range []struct {
		angle float64
		group [2]int
	}{
		{0, [2]int{9, 10}},
		{90, [2]int{6, 7}},
		{180, [2]int{3, 4}},
		{270, [2]int{0, 1}},
	} {
		spatial := s1VoiceLights(cyan, &test.angle)
		var want [s1RingLEDs][3]int
		for _, group := range test.group {
			want[group] = cyan
		}
		pwm := s1RingLightsByPWM(spatial)
		if pwm != want || s1RingLightsByPosition(pwm) != spatial {
			t.Errorf("angle %.0f°: got PWM frame %v, want %v", test.angle, pwm, want)
		}
	}
}

func TestS1StandbyRingUsesPlaybackState(t *testing.T) {
	now := time.Now()
	prefs := s1DefaultRing
	dark := [s1RingLEDs][3]int{}
	standby := s1VoiceLights(prefs.Idle, nil)
	if lights := s1IdleOrMusicLights(now, prefs, false, false); lights != standby {
		t.Fatal("paused or stopped playback did not show the standby color")
	}
	if lights := s1IdleOrMusicLights(now, prefs, true, false); lights != dark {
		t.Fatal("disabled music effects fell back to standby while playing")
	}
	prefs.Visualizer = true
	if lights := s1IdleOrMusicLights(now, prefs, true, false); lights != dark {
		t.Fatal("quiet playback fell back to standby with music effects enabled")
	}
	prefs.Standby = false
	if lights := s1IdleOrMusicLights(now, prefs, false, false); lights != dark {
		t.Fatal("disabled standby setting lit the paused ring")
	}
}

func TestS1WakeDirectionIgnoresSingleLateAngle(t *testing.T) {
	now := time.Now()
	var history s1DirectionHistory
	for i, angle := range []float64{5, 355, 0, 140} {
		history.add(s1DirectionFrame{
			at:    now.Add(time.Duration(i-4) * 40 * time.Millisecond),
			power: 1, angle: angle, valid: true,
		})
	}
	if angle, ok := history.direction(now); !ok || math.Abs(math.Remainder(angle, 360)) > 1 {
		t.Fatalf("direction = %.0f°, valid %v, want 0°", angle, ok)
	}
}

func TestS1WakeDirectionSuppressesUncertainEstimates(t *testing.T) {
	now := time.Now()
	var history s1DirectionHistory
	for i := range 3 {
		history.add(s1DirectionFrame{
			at:    now.Add(time.Duration(i-4) * 40 * time.Millisecond),
			power: 1, angle: 140, valid: true,
		})
	}
	history.add(s1DirectionFrame{at: now, power: 16})
	if angle, ok := history.direction(now); ok {
		t.Fatalf("accepted a quiet direction %.0f° during a louder unlocalized sound", angle)
	}
	if angle, ok := history.direction(now.Add(s1DirectionAge)); ok {
		t.Fatalf("accepted an expired direction %.0f°", angle)
	}
}

func TestS1ContactFiltersAdjacentKeyOnRelease(t *testing.T) {
	var contact s1KeyContact
	for _, event := range []s1KeyEvent{
		{0, s1KeyVolumeUp, 1},
		{240 * time.Millisecond, s1KeyVolumeUp, 0},
		{240 * time.Millisecond, s1KeyMicMute, 1},
		{270 * time.Millisecond, s1KeyMicMute, 0},
	} {
		contact.observe(event)
	}
	if code := contact.key(); code != s1KeyVolumeUp {
		t.Fatalf("got key %d, want volume up", code)
	}
	contact = s1KeyContact{}
	contact.observe(s1KeyEvent{time.Second, s1KeyMicMute, 1})
	contact.observe(s1KeyEvent{time.Second + 120*time.Millisecond, s1KeyMicMute, 0})
	if code := contact.key(); code != s1KeyMicMute {
		t.Fatalf("got key %d, want microphone mute", code)
	}
}

func TestS1SpeechTakesPriorityOverVolumePrompts(t *testing.T) {
	var q s1PromptQueue
	for i := 0; i < 6; i++ {
		q.enqueue(s1VolumePrompt)
	}
	q.enqueue("go_to_sleep_hand_1")
	for _, want := range []string{"go_to_sleep_hand_1", s1VolumePrompt, ""} {
		if got := q.next(); got != want {
			t.Fatalf("got prompt %q, want %q", got, want)
		}
	}
}

func TestS1DirectionSuppressesKeyNoiseAndRecovers(t *testing.T) {
	now := time.Now()
	var history s1DirectionHistory
	for i := range 3 {
		history.add(s1DirectionFrame{at: now.Add(time.Duration(i-3) * 40 * time.Millisecond), power: 1, angle: 90, valid: true})
	}
	if _, ok := history.direction(now); !ok {
		t.Fatal("missing direction before key press")
	}
	deadline := now.Add(s1KeyDirectionTail)
	history.suppressUntil(deadline)
	for i := range 3 {
		history.add(s1DirectionFrame{at: now.Add(time.Duration(i) * 40 * time.Millisecond), power: 10, angle: 90, valid: true})
	}
	if _, ok := history.direction(now.Add(100 * time.Millisecond)); ok {
		t.Fatal("published a direction during the key guard")
	}
	if _, ok := history.direction(deadline); ok {
		t.Fatal("reused old or inhibited direction samples after the key guard")
	}
	for i := range 3 {
		history.add(s1DirectionFrame{at: deadline.Add(time.Duration(i) * 40 * time.Millisecond), power: 1, angle: 270, valid: true})
	}
	if angle, ok := history.direction(deadline.Add(120 * time.Millisecond)); !ok || angle != 270 {
		t.Fatalf("direction after key guard = %.0f°, valid %v, want 270°", angle, ok)
	}
}
