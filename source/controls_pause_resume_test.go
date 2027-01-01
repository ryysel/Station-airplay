package main

import (
	"context"
	"testing"
	"time"
)

func TestSenderResumeClearsLocalPauseWindow(t *testing.T) {
	c, r, s := testControls()
	ind := &mockIndicationStation{mockStation: s}
	c.station = ind
	c.cfg.NativeVolume = false
	off := false
	c.cfg.SpectrumMode, c.cfg.Spectrum = "palette", &off
	c.spectrum = newSpectrumTap(t.TempDir())
	c.spectrum.coverColor, c.spectrum.haveCoverColor = [3]float64{1, 0, 0}, true
	r.s.Connected = true
	ctx := context.Background()
	now := time.Now()

	// Sender paused by voice: the local window is armed while the sender
	// already reports non-playing state.
	r.s.Active = false
	r.s.PlayerState = "Stopped"
	if err := c.tick(ctx, now); err != nil {
		t.Fatal(err)
	}
	c.pausedUntil = now.Add(30 * time.Minute)
	if err := c.tick(ctx, now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if c.ledPlay.Load() || c.ledSolid.Load() {
		t.Fatal("paused sender must keep the calm frame")
	}

	// A tick that still sees Playing from before the pause command must not
	// accidentally drop the window while lastState is also Playing.
	c.lastState.PlayerState = "Playing"
	r.s.Active = true
	r.s.PlayerState = "Playing"
	if err := c.tick(ctx, now.Add(2*time.Second)); err != nil {
		t.Fatal(err)
	}
	if c.pausedUntil.IsZero() {
		t.Fatal("same-state Playing tick cleared the local pause window")
	}

	// Sender resumes from Playing after the paused state: now clear it and
	// hand the ring back to the artwork fill.
	r.s.PlayerState = "Paused"
	if err := c.tick(ctx, now.Add(3*time.Second)); err != nil {
		t.Fatal(err)
	}
	r.s.PlayerState = "Playing"
	if err := c.tick(ctx, now.Add(4*time.Second)); err != nil {
		t.Fatal(err)
	}
	if !c.pausedUntil.IsZero() {
		t.Fatal("sender resume left the local pause window armed")
	}
	if c.ledPlay.Load() || !c.ledSolid.Load() {
		t.Fatalf("artwork fill not restored: play=%t solid=%t", c.ledPlay.Load(), c.ledSolid.Load())
	}
}

func TestSenderResumeAcrossPolls(t *testing.T) {
	for _, order := range []string{"together", "active-first", "playing-first", "playing-first-timeout", "pause-again"} {
		t.Run(order, func(t *testing.T) {
			c, r, m := testControls()
			c.station = &mockIndicationStation{mockStation: m}
			off := false
			c.cfg = controlsConfig{Voice: true, LEDs: true, SpectrumMode: "palette", Spectrum: &off}
			c.spectrum = newSpectrumTap(t.TempDir())
			c.spectrum.coverColor, c.spectrum.haveCoverColor = [3]float64{1, 0, 0}, true
			r.s.Connected = true
			ctx, now := context.Background(), time.Now()
			tick := func(active bool, state string, paused bool) {
				t.Helper()
				now = now.Add(250 * time.Millisecond)
				r.s.Active, r.s.PlayerState = active, state
				if err := c.tick(ctx, now); err != nil {
					t.Fatal(err)
				}
				if now.Before(c.pausedUntil) != paused || c.ledSolid.Load() == paused {
					t.Fatalf("Active=%t PlayerState=%q: paused=%t solid=%t, want paused=%t", active, state, now.Before(c.pausedUntil), c.ledSolid.Load(), paused)
				}
			}
			pause := func(id string) {
				t.Helper()
				e := speechEvent{Phase: "recognition", RequestID: id, Transcript: "пауза", Final: true}
				if err := c.speech(ctx, e, now); err != nil {
					t.Fatal(err)
				}
				if err := c.speech(ctx, speechEvent{Phase: "idle"}, now); err != nil {
					t.Fatal(err)
				}
			}
			tick(true, "Playing", false)
			pause("first")
			tick(true, "Playing", true) // reply from before the command
			tick(false, "Paused", true)
			switch order {
			case "active-first":
				tick(true, "Paused", true)
			case "playing-first", "playing-first-timeout", "pause-again":
				tick(false, "Playing", true)
				tick(false, "Playing", true)
				if order == "playing-first-timeout" {
					r.fail = true
					tick(true, "Playing", true) // only the cached reply is available
					r.fail = false
				}
				if order == "pause-again" {
					pause("second")
					tick(true, "Playing", true)
					tick(false, "Paused", true)
				}
			}
			tick(true, "Playing", false)
		})
	}
}
