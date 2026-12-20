// SPDX-License-Identifier: GPL-2.0-only
package acoustics

import (
	"encoding/json"
	"math"
	"math/rand"

	"testing"
)

func TestS1SweepEchoAlignment(t *testing.T) {
	for _, lag := range []int{44, 46, 139, 140, 192, 300} {
		capture := make([]int16, Rate*3*10)
		for i, r := range Sweep() {
			k := (i + Rate*3/10) * 10
			capture[k+8], capture[k+9] = r, r
			for m := 0; m < 4; m++ {
				capture[k+lag*10+m] = r / 2
			}
		}
		profile, err := MeasureRoomArray(capture)
		if err != nil || !profile.Array.QualityOK {
			t.Fatal(lag, err)
		}
		ir := profile.EarlyIR
		if len(ir[0]) == 0 {
			if lag <= 254 {
				t.Fatal(lag)
			}
			t.Logf("%d: skip warm start", lag)
			continue
		}
		peak := 0
		for i, v := range ir[0] {
			if math.Abs(float64(v)) > math.Abs(float64(ir[0][peak])) {
				peak = i
			}
		}
		rng := rand.New(rand.NewSource(14))
		var e PlaybackEcho
		e.Configure(&profile)
		ref := make([]int16, 160*20)
		var mic, res float64
		for frame := 0; frame < 20; frame++ {
			var in [1600]int16
			var out [640]int16
			for i := 0; i < 160; i++ {
				k := frame*160 + i
				ref[k] = int16(rng.Intn(14000) - 7000)
				in[i*10+8], in[i*10+9] = ref[k], ref[k]
				if k >= lag {
					for m := 0; m < 4; m++ {
						in[i*10+m] = ref[k-lag] / 2
					}
				}
			}
			e.Cancel(in[:], out[:])
			if frame < 4 {
				for i := 0; i < 160; i++ {
					mic += math.Pow(float64(in[i*10]), 2)
					res += math.Pow(float64(out[i*4]), 2)
				}
			}
		}
		if e.preDelay+peak != lag || res > .02*mic {
			t.Fatal(lag, peak, res/mic)
		}
		t.Logf("delay %d measured %.3f peak %d alignment %d first 40ms residual %.2f dB", lag, profile.DelayMs, peak, e.preDelay+peak, 10*math.Log10(res/mic))
	}
}

func s1SweepForTest() []int16 {
	c := make([]int16, Rate*3*10)
	for i, r := range Sweep() {
		row := (i + 4500) * 10
		c[row+8], c[row+9] = r, r
		for ch := 1; ch < 4; ch++ {
			c[row+440+ch] = r / 2
		}
	}
	return c
}

func TestS1ArrayFaultsAndLegacy(t *testing.T) {
	c := s1SweepForTest()
	p, err := MeasureRoomArray(c)
	if err != nil || p.Array.Mics[0].Status != "fault" || p.ReferenceOffset() != 32 || p.EarlyIR[0] != nil {
		t.Fatal(p, err)
	}
	encoded, err := json.Marshal(p)
	var restored RoomProfile
	if err != nil || json.Unmarshal(encoded, &restored) != nil || restored.ReferenceOffset() != 32 || restored.EarlyIR != nil {
		t.Fatal(string(encoded))
	}
	var echo PlaybackEcho
	echo.Configure(&p)
	if echo.warmTarget != 12 {
		t.Fatal("no warm start")
	}
	echo.Configure(&RoomProfile{DelayMs: 2.75})
	if echo != (PlaybackEcho{}) {
		t.Fatal("stale calibration")
	}
	for i := 0; i < len(c); i += 10 {
		c[i+1] = 0
	}
	if _, err := MeasureRoomArray(c); err == nil {
		t.Fatal("accepted two silent mics")
	}
	c = s1SweepForTest()
	for i := 0; i < 30; i++ {
		c[i*10+1] = 32767
	}
	if _, err := MeasureRoomArray(c); err == nil {
		t.Fatal("accepted clipped and silent mics")
	}
}

func BenchmarkS1ArraySweep(b *testing.B) {
	c := s1SweepForTest()
	b.ResetTimer()
	for range b.N {
		if _, err := MeasureRoomArray(c); err != nil {
			b.Fatal(err)
		}
	}
}

func TestS1PlaybackDirection(t *testing.T) {
	pos := [][2]float64{{0, .035}, {.035, 0}, {0, -.035}, {-.035, 0}}
	pcm := make([]int16, 640*4)
	if _, _, ok := S1PlaybackBearing(pcm, pos); ok {
		t.Fatal("silence")
	}
	for deg := 0; deg < 360; deg += 15 {
		sn, cs := math.Sincos(float64(deg) * math.Pi / 180)
		for i := range 640 {
			for ch, p := range pos {
				x := (float64(i)/Rate + (p[0]*sn+p[1]*cs)/343) * 2 * math.Pi
				pcm[i*4+ch] = int16(math.Round(48*math.Sin(310*x) + 18*math.Sin(940*x) + 12*math.Sin(1810*x)))
			}
		}
		angle, conf, ok := S1PlaybackBearing(pcm, pos)
		if !ok || conf < .4 || conf > 1 || math.Abs(math.Remainder(angle-float64(deg), 360)) > 15 {
			t.Fatalf("%d %v %v %v", deg, angle, conf, ok)
		}
	}
	if n := testing.AllocsPerRun(10, func() { S1PlaybackBearing(pcm, pos) }); n != 0 {
		t.Fatalf("allocated %v times per frame", n)
	}
}
