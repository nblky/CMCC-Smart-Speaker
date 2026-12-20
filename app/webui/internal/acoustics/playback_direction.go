// SPDX-License-Identifier: GPL-2.0-only
package acoustics

import (
	"math"
	"math/cmplx"
)

// Adapted from PR #1 (f0d0535). Only the playback fallback needs GCC-PHAT.
// S1 gathers 640 samples per mic. Overlap the two end windows without
// allocating FFTs or pair spectra on the heap at each analysis interval.
func S1PlaybackBearing(pcm []int16, positions [][2]float64) (float64, float64, bool) {
	const stride, mics, frames, win = 4, 4, 640, 512
	if len(pcm) != frames*stride || len(positions) != mics {
		return 0, 0, false
	}
	const fftN = 512
	starts := [2]int{0, frames - win}
	var hann [win]float64
	for i := range hann {
		hann[i] = 0.5 * (1 - math.Cos(2*math.Pi*float64(i)/float64(win-1)))
	}

	const (
		kLo     = 250 * fftN / Rate
		kHi     = 3600 * fftN / Rate
		numBins = kHi - kLo + 1
	)
	var chEnergy [mics]float64
	var crossAcc [6][numBins]complex128
	var spec [mics][fftN]complex128
	for _, st := range starts {
		for ch := 0; ch < mics; ch++ {
			var sum float64
			for i := 0; i < win; i++ {
				sum += float64(pcm[(st+i)*stride+ch])
			}
			mean := sum / float64(win)
			buf := spec[ch][:]
			clear(buf)
			var en float64
			for i := 0; i < win; i++ {
				v := float64(pcm[(st+i)*stride+ch]) - mean
				en += v * v
				buf[i] = complex(v*hann[i], 0)
			}
			chEnergy[ch] += en / float64(win)
			transform(buf, false)
		}
		pairIdx := 0
		for l := 0; l < mics; l++ {
			for r := l + 1; r < mics; r++ {
				acc := crossAcc[pairIdx][:]
				xl, xr := spec[l][:], spec[r][:]
				for idx, k := 0, kLo; k <= kHi; idx, k = idx+1, k+1 {
					acc[idx] += xr[k] * cmplx.Conj(xl[k])
				}
				pairIdx++
			}
		}
	}
	invWins := 1.0 / float64(len(starts))
	for ch := 0; ch < mics; ch++ {
		chEnergy[ch] *= invWins
	}

	const sectors = 72
	var scores [sectors]float64
	var pairs int
	var gBuf [fftN]complex128
	var mags [numBins]float64
	var corr [67]float64

	pairIdx := 0
	for l := 0; l < mics; l++ {
		for r := l + 1; r < mics; r++ {
			acc := crossAcc[pairIdx][:]
			pairIdx++
			if min(chEnergy[l], chEnergy[r]) < 16*16 {
				continue
			}
			dx := (positions[r][0] - positions[l][0]) * Rate / 343
			dy := (positions[r][1] - positions[l][1]) * Rate / 343
			ml := int(math.Ceil(math.Hypot(dx, dy))) + 1
			if ml <= 1 || ml > 32 {
				continue
			}
			var sumMag float64
			for idx, c := range acc {
				m := cmplx.Abs(c)
				mags[idx] = m
				sumMag += m
			}
			meanMag := sumMag / float64(numBins)
			if meanMag < 1e-6 {
				continue
			}
			eps := 0.10 * meanMag
			clear(gBuf[:])
			var wsum float64
			for idx, k := 0, kLo; k <= kHi; idx, k = idx+1, k+1 {
				mag := mags[idx]
				denom := mag + eps
				wsum += mag / denom
				g := acc[idx] / complex(denom, 0)
				gBuf[k] = g
				gBuf[fftN-k] = cmplx.Conj(g)
			}
			if wsum < 1e-6 {
				continue
			}
			transform(gBuf[:], true)
			scale := float64(fftN) / (2.0 * wsum)
			best := -1.0
			for lag := -ml; lag <= ml; lag++ {
				val := real(gBuf[(lag+fftN)%fftN]) * scale
				corr[lag+ml] = val
				if val > best {
					best = val
				}
			}
			if best < 0.25 {
				continue
			}
			pairs++
			for sector := range scores {
				ang := float64(sector) * (2 * math.Pi / sectors)
				d := -dx*math.Sin(ang) - dy*math.Cos(ang)
				ix := int(math.Floor(d))
				fr := d - float64(ix)
				if ix+ml >= 0 && ix+1+ml < len(corr) {
					scores[sector] += corr[ix+ml]*(1-fr) + corr[ix+1+ml]*fr
				}
			}
		}
	}
	if pairs < 3 {
		return 0, 0, false
	}
	best := 0
	for sector, score := range scores {
		if score > scores[best] {
			best = sector
		}
	}
	for sector, score := range scores {
		distance := max(sector, best) - min(sector, best)
		if min(distance, sectors-distance) >= sectors/6 && scores[best]-score < .045*float64(pairs) {
			return 0, 0, false
		}
	}
	confidence := scores[best] / float64(pairs)
	return float64(best) * (360.0 / sectors), min(1, confidence), confidence >= 0.40
}
