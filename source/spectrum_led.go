package main

// runSpectrumLEDs paints the real PCM bands at 20 Hz. The control tick still
// owns the gates (Alice idle, speech, volume overlay, pause); it publishes a
// single atomic flag and never blocks on the LED request itself.

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"time"
)

// currentLEDLevel is shared by the animator, steady fill and clock renderer.
// The startup config is immutable; panel writes publish the live level atomically.
func currentLEDLevel(tap *spectrumTap, fallback uint8) uint8 {
	if tap != nil {
		if live := tap.ledLevel.Load(); live > 0 {
			return uint8(live)
		}
	}
	return fallback
}

func spectrumLEDLevel(cfg controlsConfig) uint8 {
	level := cfg.LEDLevel
	if level == 0 {
		level = 200
	}
	return level
}

// animationInterval is the LED frame period. 50 ms (20 fps) makes colour
// transitions and fast transients look continuous, while staying well inside
// what the station's LED API accepts.
const animationInterval = 50 * time.Millisecond

// Station 2's framebuffer is refreshed directly while led-animator is parked;
// 16 ms gives the motion a smooth 60 Hz cadence instead of visible 20 Hz steps.
const station2AnimationInterval = 16 * time.Millisecond

// blendFrames eases from the shown frame towards the next one, so a cover
// change or a band jump does not flash.
func blendFrames(shown, next []string, factor float64) []string {
	if len(shown) != len(next) {
		return append([]string(nil), next...)
	}
	out := make([]string, len(next))
	for i := range next {
		ar, ag, ab, ok := parseLedColor(shown[i])
		br, bg, bb, ok2 := parseLedColor(next[i])
		if !ok || !ok2 {
			out[i] = next[i]
			continue
		}
		blend := func(a, b int) int {
			return int(math.Round(float64(a) + float64(b-a)*factor))
		}
		out[i] = fmt.Sprintf("#%02X%02X%02X", blend(ar, br), blend(ag, bg), blend(ab, bb))
	}
	return out
}

func parseLedColor(value string) (int, int, int, bool) {
	if len(value) != 7 || value[0] != '#' {
		return 0, 0, 0, false
	}
	var rgb [3]int
	for i := 0; i < 3; i++ {
		hi := hexValue(value[1+i*2])
		lo := hexValue(value[2+i*2])
		if hi < 0 || lo < 0 {
			return 0, 0, 0, false
		}
		rgb[i] = hi*16 + lo
	}
	return rgb[0], rgb[1], rgb[2], true
}

func hexValue(c byte) int {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0')
	case c >= 'A' && c <= 'F':
		return int(c-'A') + 10
	case c >= 'a' && c <= 'f':
		return int(c-'a') + 10
	}
	return -1
}

func runSpectrumLEDs(ctx context.Context, c *sharedController, tap *spectrumTap, _ uint8) {
	interval := animationInterval
	if c.device.Model == "yandexstation_2" {
		interval = station2AnimationInterval
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	var lastErr, retryAt, slowUntil time.Time
	var backoff time.Duration
	var shown []string
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			if now.Before(retryAt) || c.preview.active(now) {
				continue
			}
			// Read the brightness every tick: the panel changes it live.
			level := currentLEDLevel(tap, 200)
			if !c.ledPlay.Load() && !c.ledSolid.Load() {
				continue
			}
			colors := tap.frame(c.ledCount, level)
			if c.ledSolid.Load() {
				colors = tap.solidFrame(c.ledCount, level)
			}
			if len(colors) == 0 {
				continue
			}
			c.ledMu.Lock()
			if ctx.Err() != nil || c.preview.active(time.Now()) {
				c.ledMu.Unlock()
				continue
			}
			if !c.ledPlay.Load() && !c.ledSolid.Load() {
				c.ledMu.Unlock()
				continue
			}
			if len(shown) != len(colors) {
				shown = append([]string(nil), colors...)
			} else {
				shown = blendFrames(shown, colors, .45)
			}
			started := time.Now()
			err := c.writeLEDColors(ctx, shown)
			c.ledMu.Unlock()
			if c.device.Model == "mango" {
				// Don't immediately submit the tick queued behind a slow
				// HTTP write. Leave time for speech and volume on Street.
				finished := time.Now()
				if err != nil || finished.Sub(started) >= 2*interval {
					slowUntil = finished.Add(2 * time.Second)
				}
				if finished.Before(slowUntil) {
					retryAt = finished.Add(interval)
				}
			}
			if err != nil {
				if errors.Is(err, errFramebufferBusy) {
					// The station has not released its LED thread yet. Keep the
					// animator alive; the next tick retries the lease.
					continue
				}
				// Drop the failed frame. Re-render from current PCM after a
				// bounded delay, rechecking speech and preview on every attempt.
				if backoff == 0 {
					backoff = 150 * time.Millisecond
				} else {
					backoff = min(2*backoff, 2*time.Second)
				}
				retryAt = time.Now().Add(backoff)
				shown = nil
				if time.Since(lastErr) > 10*time.Second {
					fmt.Fprintf(os.Stderr, "airplay spectrum: LED frame: %v\n", err)
					lastErr = time.Now()
				}
				continue
			}
			backoff = 0
		}
	}
}
