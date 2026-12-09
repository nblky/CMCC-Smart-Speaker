// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"math"
	"math/cmplx"
	"testing"
)

func TestS1EQPeaksAndBypass(t *testing.T) {
	frequencies := [...]float64{40, 1059, 2100, 3587, 4400, 6500}
	factory := s1FactoryEQ()
	bypass, cut, boost := factory, factory, factory
	bypass.Mode = 0
	cut.Mode = s1EQEnabled | s1EQCustom
	boost.Mode = cut.Mode
	for i := range factory.Gains {
		cut.Gains[i] = -s1EQMaxGain
		boost.Gains[i] = s1EQMaxGain
	}
	for _, setting := range []s1EQSettings{factory, cut, boost, bypass} {
		if !setting.valid() {
			t.Fatalf("setting should be accepted: %+v", setting)
		}
		coefficients := setting.coefficients()
		for band, freq := range frequencies {
			var words [5]complex128
			for i := range words {
				start := band*20 + i*4
				encoded := coefficients[start : start+4]
				if encoded[0] == 0x20 {
					continue
				}
				if encoded[0] == 0 || encoded[0] > 0x11 {
					t.Fatalf("band %d has invalid exponent %#x", band, encoded[0])
				}
				words[i] = complex(s1DecodeEQ(encoded), 0)
			}
			z := cmplx.Exp(complex(0, -2*math.Pi*freq/48000))
			gain := 20 * math.Log10(cmplx.Abs((words[0]+words[1]*z+words[2]*z*z)/(1-words[3]*z-words[4]*z*z)))
			want := 0.0
			if setting.Mode&s1EQEnabled != 0 {
				want = float64(setting.Gains[band]) / 10
			}
			if math.Abs(gain-want) > .02 {
				t.Fatalf("mode %d, band %d gain %.3f dB, want %.1f dB", setting.Mode, band, gain, want)
			}
		}
	}
}
