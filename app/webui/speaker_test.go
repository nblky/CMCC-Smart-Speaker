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

func TestCMCCWakeMeter(t *testing.T) {
	now := time.Now()
	packet := make([]byte, 64)
	copy(packet, "WAK1")
	for i, value := range []uint32{1, 1, 1, 3, 32768, 2, 0, 1, 1 << 28, 0, 1 << 26, 0, 1 << 24, 0, 0} {
		binary.LittleEndian.PutUint32(packet[4*(i+1):], value)
	}
	m := decodeCMCCWakeMeter(packet, now)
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
	want := cmccWakeCapture{Xruns: 2, PartialReads: 7, Interrupts: 4, Periods: 100, OverBudget: 3, MeanUs: 6200, MaxUs: 11200}
	if updated := decodeCMCCWakeMeter(v2, now); updated == nil || updated.Capture == nil || *updated.Capture != want ||
		updated.CaptureGaps != m.CaptureGaps || updated.Primary != m.Primary || len(updated.Beams) != 4 {
		t.Fatalf("unexpected WAK2 meter: %+v", updated)
	}
	if decodeCMCCWakeMeter(v2[:64], now) != nil || decodeCMCCWakeMeter(v2[:91], now) != nil {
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
	current := decodeCMCCWakeMeter(v3, now)
	if current == nil || current.Capture == nil || *current.Capture != want || len(current.Detectors) != 5 ||
		current.Detectors[0] != (cmccWakeDetector{ConfirmedFrames: 64, Hits: 2}) ||
		current.Detectors[4] != (cmccWakeDetector{ConfirmedFrames: 320, Hits: 6, SendErrors: 4}) {
		t.Fatalf("unexpected WAK3 meter: %+v", current)
	}
	if decodeCMCCWakeMeter(v3[:92], now) != nil || decodeCMCCWakeMeter(v3[:151], now) != nil {
		t.Fatal("truncated WAK3 accepted")
	}
	v4 := append(v3, 1, 0, 0, 0)
	copy(v4, "WAK4")
	spatial := decodeCMCCWakeMeter(v4, now)
	if spatial == nil || !spatial.SpatialWake || current.SpatialWake || len(spatial.Detectors) != 5 ||
		spatial.Detectors[4] != current.Detectors[4] || decodeCMCCWakeMeter(v4[:152], now) != nil {
		t.Fatalf("unexpected WAK4 meter: %+v", spatial)
	}
	v4[8] = 0
	if decodeCMCCWakeMeter(v4, now) != nil {
		t.Fatal("spatial wake accepted without render reference")
	}
	packet[12] = 0
	if len(decodeCMCCWakeMeter(packet, now).Beams) != 0 {
		t.Fatal("missing array geometry must not report beam levels")
	}
	packet[0] = 0
	if decodeCMCCWakeMeter(packet, now) != nil || decodeCMCCWakeMeter(packet[:12], now) != nil {
		t.Fatal("invalid meter packet accepted")
	}
}

func TestCMCCVolumeStepsRoundTrip(t *testing.T) {
	for step := 0; step <= 12; step++ {
		percent := cmccStepPercent(step)
		avrcp := (percent*127 + 50) / 100
		if got := cmccVolumeStep((avrcp*100 + 63) / 127); got != step {
			t.Fatalf("step %d → %d%% → AVRCP %d → step %d", step, percent, avrcp, got)
		}
	}
	if cmccVolumeStep(1) != 1 || cmccVolumeStep(100) != 12 {
		t.Fatal("a positive volume must select one of the twelve audible steps")
	}
}

func TestCMCCVolumeKeysUseBoundariesBetweenWebPercentages(t *testing.T) {
	for _, test := range []struct {
		percent, down, up int
	}{
		{0, 0, 8},
		{1, 0, 8},
		{33, 25, 42},
		{37, 33, 42},
		{100, 92, 100},
	} {
		if down, up := cmccKeyVolume(test.percent, -1), cmccKeyVolume(test.percent, 1); down != test.down || up != test.up {
			t.Errorf("%d%% gives %d%% down and %d%% up, want %d%% and %d%%", test.percent, down, up, test.down, test.up)
		}
	}
	if cmccVolumeMixer(0) != 0 || cmccVolumeMixer(100) != 255 ||
		cmccVolumeMixer(33) >= cmccVolumeMixer(37) || cmccVolumeMixer(37) >= cmccVolumeMixer(42) {
		t.Fatal("mixer does not interpolate across the hardware gain points")
	}
}

func TestCMCCLongPressThresholds(t *testing.T) {
	savedModel := model
	t.Cleanup(func() { model = savedModel })
	for _, board := range []string{"CMCC-S1", miniModel} {
		model = board
		longMute := uint16(cmccKeyMicMute)
		if board == "CMCC-S1" {
			longMute |= cmccKeyHoldFlag
		}
		for _, test := range []struct {
			code   uint16
			hold   time.Duration
			action uint16
		}{
			{cmccKeyPlayPause, 3500 * time.Millisecond, cmccKeyPlayPause | cmccKeyHoldFlag},
			{cmccKeyPhone, 6 * time.Second, speakerKeyProvision},
			{cmccKeyMicMute, 8 * time.Second, longMute},
		} {
			contact := cmccKeyContact{best: test.code, held: test.hold - time.Millisecond}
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
	for _, order := range [][2]uint16{{cmccKeyMicMute, cmccKeyPlayPause}, {cmccKeyPlayPause, cmccKeyMicMute}} {
		first, second := order[0], order[1]
		var keys miniResetKeys
		for _, step := range []struct {
			event    cmccKeyEvent
			consumed bool
			bothDown bool
		}{
			{cmccKeyEvent{code: first, value: 1}, false, false},
			{cmccKeyEvent{code: second, value: 1}, true, true},
			{cmccKeyEvent{code: second, value: 2}, false, true},
			{cmccKeyEvent{code: cmccKeyVolumeUp, value: 1}, false, true},
			{cmccKeyEvent{code: first, value: 0}, true, false},
			{cmccKeyEvent{code: first, value: 1}, true, true},
			{cmccKeyEvent{code: first, value: 0}, true, false},
			{cmccKeyEvent{code: second, value: 0}, true, false},
			{cmccKeyEvent{code: second, value: 1}, false, false},
			{cmccKeyEvent{code: second, value: 0}, false, false},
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

func TestCMCCSoundSettingsMigrateStartupPreference(t *testing.T) {
	for _, test := range []struct {
		data            string
		operation, boot bool
	}{
		{`{"operation": false}`, false, false},
		{`{"operation": false, "startup": true}`, false, true},
		{`{"operation": true, "startup": false}`, true, false},
		{`{}`, true, true},
	} {
		prefs, err := decodeCMCCSoundSettings([]byte(test.data))
		if err != nil || prefs.Operation != test.operation || prefs.Startup != test.boot || !prefs.Wake {
			t.Errorf("settings %s returned %+v, %v", test.data, prefs, err)
		}
	}
}

func TestCMCCProvisionPortalRoutes(t *testing.T) {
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
		serveCMCCProvision(recorder, httptest.NewRequest(test.method, test.url, nil))
		if recorder.Code != test.status {
			t.Errorf("%s %s gave %d, want %d", test.method, test.url, recorder.Code, test.status)
		}
		if test.status == http.StatusFound && recorder.Header().Get("Location") != "http://"+setupAddr+"/" {
			t.Errorf("wrong captive portal redirect: %v", recorder.Header())
		}
	}
	request := httptest.NewRequest("POST", "http://"+setupAddr+"/setup-wifi", strings.NewReader(`{"name":"Wifi","password":"short"}`))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("X-CMCC-Request", "1")
	recorder := httptest.NewRecorder()
	serveCMCCProvision(recorder, request)
	if recorder.Code != http.StatusBadRequest {
		t.Errorf("accepted an invalid Wi-Fi passphrase: %d", recorder.Code)
	}
}

func TestCMCCWakeLightsFollowBottomOrigin(t *testing.T) {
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
		var want [cmccRingLEDs][3]int
		for _, led := range test.lit {
			want[led] = cyan
		}
		if got := cmccVoiceLights(cyan, &test.angle); got != want {
			t.Errorf("angle %.0f°: got %v, want %v", test.angle, got, want)
		}
	}
	for i, got := range cmccVoiceLights(cyan, nil) {
		if got != cyan {
			t.Errorf("LED %d without a direction: got %v, want %v", i, got, cyan)
		}
	}
}

func TestCMCCVoiceRingPhysicalPositions(t *testing.T) {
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
		spatial := cmccVoiceLights(cyan, &test.angle)
		var want [cmccRingLEDs][3]int
		for _, group := range test.group {
			want[group] = cyan
		}
		pwm := s1RingLightsByPWM(spatial)
		if pwm != want || s1RingLightsByPosition(pwm) != spatial {
			t.Errorf("angle %.0f°: got PWM frame %v, want %v", test.angle, pwm, want)
		}
	}
}

func TestCMCCStandbyRingUsesPlaybackState(t *testing.T) {
	now := time.Now()
	prefs := cmccDefaultRing
	dark := [cmccRingLEDs][3]int{}
	standby := cmccVoiceLights(prefs.Idle, nil)
	if lights := cmccIdleOrMusicLights(now, prefs, false, false); lights != standby {
		t.Fatal("paused or stopped playback did not show the standby color")
	}
	if lights := cmccIdleOrMusicLights(now, prefs, true, false); lights != dark {
		t.Fatal("disabled music effects fell back to standby while playing")
	}
	prefs.Visualizer = true
	if lights := cmccIdleOrMusicLights(now, prefs, true, false); lights != dark {
		t.Fatal("quiet playback fell back to standby with music effects enabled")
	}
	prefs.Standby = false
	if lights := cmccIdleOrMusicLights(now, prefs, false, false); lights != dark {
		t.Fatal("disabled standby setting lit the paused ring")
	}
}

func TestCMCCWakeDirectionIgnoresSingleLateAngle(t *testing.T) {
	now := time.Now()
	var history cmccDirectionHistory
	for i, angle := range []float64{5, 355, 0, 140} {
		history.add(cmccDirectionFrame{
			at:    now.Add(time.Duration(i-4) * 40 * time.Millisecond),
			power: 1, angle: angle, valid: true,
		})
	}
	if angle, ok := history.direction(now); !ok || math.Abs(math.Remainder(angle, 360)) > 1 {
		t.Fatalf("direction = %.0f°, valid %v, want 0°", angle, ok)
	}
}

func TestCMCCWakeDirectionSuppressesUncertainEstimates(t *testing.T) {
	now := time.Now()
	var history cmccDirectionHistory
	for i := range 3 {
		history.add(cmccDirectionFrame{
			at:    now.Add(time.Duration(i-4) * 40 * time.Millisecond),
			power: 1, angle: 140, valid: true,
		})
	}
	history.add(cmccDirectionFrame{at: now, power: 16})
	if angle, ok := history.direction(now); ok {
		t.Fatalf("accepted a quiet direction %.0f° during a louder unlocalized sound", angle)
	}
	if angle, ok := history.direction(now.Add(cmccDirectionAge)); ok {
		t.Fatalf("accepted an expired direction %.0f°", angle)
	}
}

func TestCMCCContactFiltersAdjacentKeyOnRelease(t *testing.T) {
	var contact cmccKeyContact
	for _, event := range []cmccKeyEvent{
		{0, cmccKeyVolumeUp, 1},
		{240 * time.Millisecond, cmccKeyVolumeUp, 0},
		{240 * time.Millisecond, cmccKeyMicMute, 1},
		{270 * time.Millisecond, cmccKeyMicMute, 0},
	} {
		contact.observe(event)
	}
	if code := contact.key(); code != cmccKeyVolumeUp {
		t.Fatalf("got key %d, want volume up", code)
	}
	contact = cmccKeyContact{}
	contact.observe(cmccKeyEvent{time.Second, cmccKeyMicMute, 1})
	contact.observe(cmccKeyEvent{time.Second + 120*time.Millisecond, cmccKeyMicMute, 0})
	if code := contact.key(); code != cmccKeyMicMute {
		t.Fatalf("got key %d, want microphone mute", code)
	}
}

func TestCMCCSpeechTakesPriorityOverVolumePrompts(t *testing.T) {
	var q cmccPromptQueue
	for i := 0; i < 6; i++ {
		q.enqueue(cmccVolumePrompt)
	}
	q.enqueue("go_to_sleep_hand_1")
	for _, want := range []string{"go_to_sleep_hand_1", cmccVolumePrompt, ""} {
		if got := q.next(); got != want {
			t.Fatalf("got prompt %q, want %q", got, want)
		}
	}
}

func TestCMCCDirectionSuppressesKeyNoiseAndRecovers(t *testing.T) {
	now := time.Now()
	var history cmccDirectionHistory
	for i := range 3 {
		history.add(cmccDirectionFrame{at: now.Add(time.Duration(i-3) * 40 * time.Millisecond), power: 1, angle: 90, valid: true})
	}
	if _, ok := history.direction(now); !ok {
		t.Fatal("missing direction before key press")
	}
	deadline := now.Add(cmccKeyDirectionTail)
	history.suppressUntil(deadline)
	for i := range 3 {
		history.add(cmccDirectionFrame{at: now.Add(time.Duration(i) * 40 * time.Millisecond), power: 10, angle: 90, valid: true})
	}
	if _, ok := history.direction(now.Add(100 * time.Millisecond)); ok {
		t.Fatal("published a direction during the key guard")
	}
	if _, ok := history.direction(deadline); ok {
		t.Fatal("reused old or inhibited direction samples after the key guard")
	}
	for i := range 3 {
		history.add(cmccDirectionFrame{at: deadline.Add(time.Duration(i) * 40 * time.Millisecond), power: 1, angle: 270, valid: true})
	}
	if angle, ok := history.direction(deadline.Add(120 * time.Millisecond)); !ok || angle != 270 {
		t.Fatalf("direction after key guard = %.0f°, valid %v, want 270°", angle, ok)
	}
}

func TestS1WakeDirectionLightsProximityWidthAndFade(t *testing.T) {
	cyan := [3]int{0, 52, 64}
	angle := 15.0 // Core points directly at LED 6 (195°).
	lum := func(rgb [3]int) int { return rgb[0] + rgb[1] + rgb[2] }

	far := s1WakeDirectionLights(cyan, &angle, 0.0, 1.0)
	mid := s1WakeDirectionLights(cyan, &angle, 0.5, 1.0)
	near := s1WakeDirectionLights(cyan, &angle, 1.0, 1.0)

	if n := s1CountLitLEDs(far); n != 1 {
		t.Fatalf("far wake lit %d LEDs, want 1: %v", n, far)
	}
	if n := s1CountLitLEDs(mid); n != 3 {
		t.Fatalf("mid wake lit %d LEDs, want 3: %v", n, mid)
	}
	if n := s1CountLitLEDs(near); n != 5 {
		t.Fatalf("near wake lit %d LEDs, want 5: %v", n, near)
	}
	for deg := 0; deg < 360; deg++ {
		a := float64(deg)
		frame := s1WakeDirectionLights(cyan, &a, 1.0, 1.0)
		if n := s1CountLitLEDs(frame); n < 1 || n > 5 {
			t.Fatalf("near wake at %.0f° lit %d LEDs, want 1..5: %v", a, n, frame)
		}
	}
	if lum(near[6]) < 4*lum(near[5]) || lum(near[6]) < 4*lum(near[7]) {
		t.Fatalf("expected sharp core-to-first-ring drop: core=%d adj=(%d,%d)", lum(near[6]), lum(near[5]), lum(near[7]))
	}
	if lum(near[5]) < 3*lum(near[4]) || lum(near[7]) < 3*lum(near[8]) {
		t.Fatalf("expected sharp first-to-second-ring drop: r1=(%d,%d) r2=(%d,%d)", lum(near[5]), lum(near[7]), lum(near[4]), lum(near[8]))
	}
	if lum(near[3]) != 0 || lum(near[9]) != 0 {
		t.Fatalf("expected 6th/beyond LEDs off at near range: (%d, %d)", lum(near[3]), lum(near[9]))
	}
	for _, frame := range [][cmccRingLEDs][3]int{far, mid, near} {
		core := lum(frame[6])
		if core == 0 {
			t.Fatalf("core LED 6 is dark: %v", frame)
		}
		for i, rgb := range frame {
			if i != 6 && lum(rgb) >= core {
				t.Fatalf("LED %d (%d) is not dimmer than core LED 6 (%d): %v", i, lum(rgb), core, frame)
			}
		}
		// Monotonic decay outward over 1..3 steps from core LED 6.
		for step := 1; step <= 3; step++ {
			if lum(frame[6+step]) > lum(frame[6+step-1]) || lum(frame[6-step]) > lum(frame[6-step+1]) {
				t.Fatalf("non-monotonic falloff around step %d: %v", step, frame)
			}
		}
	}
	midPointAngle := 0.0
	midPoint := s1WakeDirectionLights(cyan, &midPointAngle, 0.0, 1.0)
	if n := s1CountLitLEDs(midPoint); n != 2 || lum(midPoint[5]) == 0 || lum(midPoint[6]) == 0 {
		t.Fatalf("far midpoint wake expected 2 bright LEDs at 5,6: got n=%d %v", n, midPoint)
	}
	faded := s1WakeDirectionLights(cyan, &angle, 1.0, 0.5)
	if lum(faded[6]) >= lum(near[6]) || lum(faded[6]) == 0 {
		t.Fatalf("expected fade=0.5 core (%d) strictly between 0 and full (%d)", lum(faded[6]), lum(near[6]))
	}
}

func TestEstimateVoiceProximity(t *testing.T) {
	far := estimateVoiceProximity(-46, 0.40, 1.1)
	mid := estimateVoiceProximity(-34, 0.62, 2.5)
	near := estimateVoiceProximity(-21, 0.85, 4.8)
	if far < 0 || near > 1 || !(far < mid && mid < near) {
		t.Fatalf("unexpected proximity progression: far=%.3f mid=%.3f near=%.3f", far, mid, near)
	}
}
