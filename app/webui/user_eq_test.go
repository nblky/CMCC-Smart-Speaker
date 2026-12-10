// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"bytes"
	"fmt"
	"math"
	"math/cmplx"
	"testing"
)

func TestUserEQBothBoardRates(t *testing.T) {
	for _, rate := range []int{44100, 48000} {
		for _, enabled := range []bool{false, true} {
			s := userEQSettings{Enabled: enabled, Profile: "factory"}
			if !enabled {
				s.Profile = "rock"
			}
			if got := string(renderUserCurve(s, rate)); got != fmt.Sprintf("%d 0 1\n", rate) {
				t.Fatal("expected bit-transparent bypass", got)
			}
		}
		for i, hz := range userEQHz {
			for _, db := range []int{-15, 15} {
				s := userEQSettings{Enabled: true, Profile: "custom"}
				s.Custom[i] = db * 2
				var sr, count int
				var gain float64
				var f peakFilter
				r := bytes.NewReader(renderUserCurve(s, rate))
				_, err := fmt.Fscan(r, &sr, &count, &gain, &f.b0, &f.b1, &f.b2, &f.a1, &f.a2)
				if err != nil || sr != rate || count != 1 {
					t.Fatal(rate, hz, err)
				}
				z := cmplx.Exp(complex(0, -2*math.Pi*float64(hz)/float64(rate)))
				h := (complex(f.b0, 0) + complex(f.b1, 0)*z + complex(f.b2, 0)*z*z) / (1 + complex(f.a1, 0)*z + complex(f.a2, 0)*z*z)
				dbAtCenter := 20 * math.Log10(cmplx.Abs(h))
				if math.Abs(dbAtCenter-float64(db)) > 1e-5 || gain*cmplx.Abs(h) > 1.001 || gain > 1 {
					t.Fatal(rate, hz, dbAtCenter, gain)
				}
			}
		}
	}
}
