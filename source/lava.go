// Adapted from Station-Music-Light PR #2; see LICENSES/Station-Music-Light-MIT.txt.
package main

import (
	"math"
	"math/rand"
	"sync"
	"time"
)

// Use the receiver's PCM analysis and existing LED lease. No extra PCM
// reader, file watcher or second framebuffer writer is needed.
type lavaAnimator struct {
	mu                        sync.Mutex // Never hold the PCM input lock while rendering a frame.
	bands, peaks              [8]float64
	energy, drum, t, colorPos float64
	last                      time.Time
	offset, speed, phase      [8]float64
}

func (v *lavaAnimator) initMotion() {
	if v.speed[0] != 0 {
		return
	}
	rng := rand.New(rand.NewSource(time.Now().UnixNano()))
	for i := range v.offset {
		v.offset[i] = rng.Float64()
		v.speed[i] = 0.65 + rng.Float64()*0.7
		v.phase[i] = rng.Float64() * 2 * math.Pi
	}
}

var lavaPalette = [][3]float64{
	{0, 217.0 / 255, 1}, {63.0 / 255, 107.0 / 255, 1}, {180.0 / 255, 76.0 / 255, 1},
	{1, 63.0 / 255, 212.0 / 255}, {0, 229.0 / 255, 155.0 / 255}, {1, 210.0 / 255, 63.0 / 255},
}

func lavaColor(colors [][3]float64, pos float64) [3]float64 {
	if len(colors) == 1 {
		return colors[0]
	}
	pos -= math.Floor(pos)
	x := pos * float64(len(colors))
	i0 := int(math.Floor(x)) % len(colors)
	i1 := (i0 + 1) % len(colors)
	f := x - math.Floor(x)
	f = f * f * (3 - 2*f)
	a, b := colors[i0], colors[i1]
	return [3]float64{a[0] + (b[0]-a[0])*f, a[1] + (b[1]-a[1])*f, a[2] + (b[2]-a[2])*f}
}

func lavaMax(a, b, c float64) float64 { return math.Max(a, math.Max(b, c)) }

func lavaByte(v float64) int {
	if v < 0 || math.IsNaN(v) {
		return 0
	}
	if v > 1 {
		return 255
	}
	return int(math.Round(v * 255))
}

func (v *lavaAnimator) frame(now time.Time, bands [8]float64, count int, panel bool, gain [3]float64, brightScale, ceiling float64) []string {
	if count <= 0 {
		return nil
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	v.initMotion()
	out := make([]string, count)
	dt := now.Sub(v.last).Seconds()
	if dt <= 0 || dt > 0.5 {
		dt = 0.05
	}
	v.last = now
	v.t += dt
	attack := 1 - math.Exp(-dt/0.09)
	release := 1 - math.Exp(-dt/0.45)
	for i := range v.bands {
		a := release
		if bands[i] > v.bands[i] {
			a = attack
		}
		v.bands[i] += (bands[i] - v.bands[i]) * a
		v.peaks[i] = math.Max(v.bands[i], v.peaks[i]*math.Exp(-dt/0.50))
	}
	low := lavaMax(v.bands[0], 0.88*v.bands[1], 0.68*v.bands[2])
	mid := 0.45*v.bands[3] + 0.35*v.bands[4] + 0.20*v.bands[5]
	high := math.Max(v.bands[6], 0.85*v.bands[7])
	peakLow := lavaMax(v.peaks[0], 0.88*v.peaks[1], 0.68*v.peaks[2])
	peakMid := 0.45*v.peaks[3] + 0.35*v.peaks[4] + 0.20*v.peaks[5]
	peakHigh := math.Max(v.peaks[6], 0.85*v.peaks[7])
	targetEnergy := (low + mid + high) / 3
	v.energy += (targetEnergy - v.energy) * (1 - math.Exp(-dt/0.12))
	drumTarget := math.Max(peakLow, math.Max(peakMid, peakHigh))
	if drumTarget > v.drum {
		v.drum += (drumTarget - v.drum) * (1 - math.Exp(-dt/0.055))
	} else {
		v.drum += (drumTarget - v.drum) * (1 - math.Exp(-dt/0.24))
	}

	groupAmp := func(base, peak float64) float64 {
		val := base + 0.45*(peak-base)
		if val < 0 {
			val = 0
		}
		if val > 1 {
			val = 1
		}
		return 0.12 + 0.88*math.Pow(val, 0.95)
	}
	amps := [3]float64{groupAmp(low, peakLow), groupAmp(mid, peakMid), groupAmp(high, peakHigh)}

	bg := [3]float64{0, 1.0 / 255, 30.0 / 255}
	const spots = 5
	v.colorPos += dt * (0.040 + 0.065*v.energy)
	v.colorPos -= math.Floor(v.colorPos)
	accum := make([][3]float64, count)
	bgGain := 0.86 + 0.14*math.Min(1, v.energy*1.4)
	for i := 0; i < count; i++ {
		accum[i][0] = bg[0] * bgGain
		accum[i][1] = bg[1] * bgGain
		accum[i][2] = bg[2] * bgGain
	}

	if panel && count == len(station2LEDPositions) {
		breath := 0.92 + 0.08*math.Sin(v.t*2.3)
		for j := 0; j < spots; j++ {
			grp := j % 3
			amp := amps[grp]
			phase := v.phase[j%8]
			// Spot 0 is the livelier percussion/drum spot: it follows the
			// sharpest peak across bands and pulses stronger and faster.
			if j == 0 {
				amp = 0.14 + 0.86*math.Min(1, v.drum)
			}
			// Lava pools are large and keep swelling with the energy and the
			// beat, instead of sitting as small fixed dots on the ring.
			radius := 0.24 + 0.11*math.Min(1, v.energy*1.15) + 0.055*amp
			radius += 0.028 * math.Sin(v.t*1.45+phase)
			if j == 0 {
				radius += 0.05 * amp
			}
			sp := v.speed[j%8]
			angX := v.t*0.37*sp + phase
			angY := v.t*0.31*v.speed[(j+3)%8] + v.phase[(j+5)%8]
			cx := 0.50 + 0.35*math.Sin(angX) + 0.04*math.Sin(v.t*1.1+phase)
			cy := 0.50 + 0.35*math.Cos(angY) + 0.04*math.Cos(v.t*0.95+v.phase[(j+2)%8])
			col := lavaColor(lavaPalette, v.colorPos+float64(j)*0.27+float64(grp)*0.09)
			glow := breath * (0.86 + 0.14*math.Sin(v.t*2.7+phase*1.7))
			for i := 0; i < count && i < len(station2LEDPositions); i++ {
				if i == 88 {
					continue
				}
				p := station2LEDPositions[i]
				d := math.Abs(p.x-cx) + math.Abs(p.y-cy)
				if d >= radius {
					continue
				}
				w := 1 - d/radius
				w = w * w * (3 - 2*w)
				w *= amp * glow
				accum[i][0] += col[0] * w
				accum[i][1] += col[1] * w
				accum[i][2] += col[2] * w
			}
		}
	} else {
		// 1D fallback for ring/logo models.
		span := float64(count)
		for j := 0; j < spots; j++ {
			grp := j % 3
			amp := amps[grp]
			if j == 0 {
				amp = 0.08 + 0.92*math.Min(1, v.drum)
			}
			sigma := 0.055 + 0.045*amp
			center := math.Mod(v.offset[j%8]+v.t*0.055*v.speed[j%8], 1.0)
			center += 0.05 * math.Sin(v.t*0.25+v.phase[j%8])
			center = math.Mod(center+1, 1)
			col := lavaColor(lavaPalette, v.colorPos+float64(j)*0.29+float64(grp)*0.11)
			for _, cpos := range []float64{center, center + 1, center - 1} {
				lo := int(math.Floor((cpos-4*sigma)*span)) - 1
				hi := int(math.Ceil((cpos+4*sigma)*span)) + 1
				if lo < 0 {
					lo = 0
				}
				if hi >= count {
					hi = count - 1
				}
				for i := lo; i <= hi; i++ {
					p := float64(i) / span
					d := p - cpos
					w := math.Exp(-(d * d) / (2 * sigma * sigma))
					if w < 0.002 {
						continue
					}
					w *= amp
					accum[i][0] += col[0] * w
					accum[i][1] += col[1] * w
					accum[i][2] += col[2] * w
				}
			}
		}
	}

	for i := 0; i < count; i++ {
		rgb := accum[i]
		for ch := range rgb {
			rgb[ch] *= brightScale * gain[ch]
			if ceiling > 0 {
				rgb[ch] = math.Min(rgb[ch], ceiling)
			}
		}
		out[i] = lavaHexColor(lavaByte(rgb[0]), lavaByte(rgb[1]), lavaByte(rgb[2]))
	}
	return out
}

const lavaHexDigits = "0123456789ABCDEF"

func lavaHexColor(r, g, b int) string {
	var buf [7]byte
	buf[0] = '#'
	buf[1] = lavaHexDigits[(r>>4)&15]
	buf[2] = lavaHexDigits[r&15]
	buf[3] = lavaHexDigits[(g>>4)&15]
	buf[4] = lavaHexDigits[g&15]
	buf[5] = lavaHexDigits[(b>>4)&15]
	buf[6] = lavaHexDigits[b&15]
	return string(buf[:])
}
