package main

import (
	"context"
	"testing"
	"time"
)

func TestConnectionBeforePlaybackStartsVolumeAndIndication(t *testing.T) {
	c, r, s := testControls()
	ctx, now := context.Background(), time.Now()
	r.s.Active, r.s.Connected, r.s.DB = false, true, percentDB(90)
	s.v = 25
	if err := c.tick(ctx, now); err != nil {
		t.Fatal(err)
	}
	if !c.active || len(r.volumes) != 1 || r.volumes[0] != percentDB(25) || len(s.frames) != 1 || len(s.sets) != 0 {
		t.Fatalf("connection not handled before audio: active=%v volume=%v frames=%d native=%v", c.active, r.volumes, len(s.frames), s.sets)
	}
	r.s.DB = percentDB(25)
	r.s.Active = true
	if err := c.tick(ctx, now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if len(r.volumes) != 1 {
		t.Fatal("audio start repeated the connection handoff")
	}
	r.s.Active, r.s.Connected, r.s.Available, r.s.Client = false, false, false, ""
	_ = c.tick(ctx, now.Add(2*time.Second))
	if c.active || s.off != 1 {
		t.Fatal("indication survived actual disconnect")
	}
}

func TestRetainedClassicMetadataDoesNotInventConnectedSession(t *testing.T) {
	c, r, s := testControls()
	r.s.Active, r.s.Connected = false, false
	if err := c.tick(context.Background(), time.Now()); err != nil {
		t.Fatal(err)
	}
	if c.active || len(r.volumes) != 0 || len(s.frames) != 0 {
		t.Fatal("retained metadata treated as attachment")
	}
}

func TestConnectedFramebufferUsesDimFrameBeforeAudio(t *testing.T) {
	c, r, s := testControls()
	c.cfg.NativeVolume = false
	ind := &mockIndicationStation{mockStation: s}
	c.station = ind
	r.s.Active, r.s.Connected = false, true
	ctx, now := context.Background(), time.Now()
	_ = c.tick(ctx, now)
	if len(ind.states) != 1 || ind.states[0] != "paused" {
		t.Fatal(ind.states)
	}
	r.s.Active = true
	_ = c.tick(ctx, now.Add(time.Second))
	if len(ind.states) != 2 || ind.states[1] != "playing" {
		t.Fatal(ind.states)
	}
}

type busyFramebufferStation struct{ *mockStation }

func (s busyFramebufferStation) Indicate(context.Context, string, uint8) error {
	return errFramebufferBusy
}

func TestForeignFramebufferYieldIsNotAnErrorOrBlank(t *testing.T) {
	c, r, s := testControls()
	c.station = busyFramebufferStation{s}
	c.ledOwned = true
	c.ledRefreshAt = time.Time{}
	ctx, now := context.Background(), time.Now()
	if err := c.tick(ctx, now); err != nil {
		t.Fatal("cooperative LED yield surfaced as transport error", err)
	}
	if c.ledOwned || s.off != 0 {
		t.Fatal("claimed/blanked a foreign framebuffer")
	}
	r.s.Active, r.s.Available, r.s.Connected, r.s.Client = false, false, false, ""
	_ = c.tick(ctx, now.Add(time.Second))
	c.close(ctx)
	if s.off != 0 {
		t.Fatal("disconnect blanked vendor frame after yield")
	}
}

func TestFramebufferSolidArtworkFollowsPlayback(t *testing.T) {
	c, r, s := testControls()
	ind := &mockIndicationStation{mockStation: s}
	c.station = ind
	c.cfg.NativeVolume = false
	off := false
	c.cfg.SpectrumMode, c.cfg.Spectrum = "palette", &off
	c.spectrum = newSpectrumTap(t.TempDir()) // no PCM analyser in this mode
	r.s.Connected = true
	now := time.Now()
	check := func(step string, solid bool, wantIndication string) {
		t.Helper()
		ind.states = nil
		now = now.Add(4 * time.Second) // include the periodic indication refresh
		if err := c.tick(context.Background(), now); err != nil {
			t.Fatal(err)
		}
		if c.ledPlay.Load() || c.ledSolid.Load() != solid {
			t.Fatalf("%s: play=%t solid=%t", step, c.ledPlay.Load(), c.ledSolid.Load())
		}
		if wantIndication == "" {
			if len(ind.states) != 0 {
				t.Fatalf("%s: painted over artwork: %v", step, ind.states)
			}
		} else if len(ind.states) != 1 || ind.states[0] != wantIndication {
			t.Fatalf("%s: indication %v, want %s", step, ind.states, wantIndication)
		}
	}
	check("waiting for cover", false, "playing")
	c.spectrum.coverColor, c.spectrum.haveCoverColor = [3]float64{1, 0, 0}, true
	check("cover arrived", true, "")
	check("steady playback", true, "")
	r.s.PlayerState = "Paused" // Active can lag the sender
	check("sender paused", false, "paused")
	r.s.PlayerState = "Stopped"
	check("sender stopped", false, "paused")
	r.s.PlayerState, r.s.Active = "", false
	check("connected without audio", false, "paused")
	r.s.Active = true
	check("resumed", true, "")
	c.pausedUntil = now.Add(time.Minute)
	check("local pause", false, "paused")
}

func TestFramebufferSpectrumWaitsForAudio(t *testing.T) {
	for _, mode := range []string{"palette", "lava", "eq"} {
		t.Run(mode, func(t *testing.T) {
			c, r, s := testControls()
			ind := &mockIndicationStation{mockStation: s}
			c.station = ind
			c.cfg.NativeVolume = false
			pcm := mode == "palette" // lava and eq force PCM even with the checkbox off
			c.cfg.SpectrumMode, c.cfg.Spectrum = mode, &pcm
			c.spectrum = newSpectrumTap(t.TempDir())
			c.spectrum.haveCoverColor = true
			r.s.Connected = true
			ctx, now := context.Background(), time.Now()
			if err := c.tick(ctx, now); err != nil {
				t.Fatal(err)
			}
			if c.ledPlay.Load() || c.ledSolid.Load() || len(ind.states) != 1 {
				t.Fatal("cover flashed before PCM")
			}
			c.spectrum.state.status = "playing"
			if err := c.tick(ctx, now.Add(time.Second)); err != nil {
				t.Fatal(err)
			}
			if !c.ledPlay.Load() || c.ledSolid.Load() || len(ind.states) != 1 {
				t.Fatal("spectrum did not take over")
			}
			r.s.Active = false
			if err := c.tick(ctx, now.Add(2*time.Second)); err != nil {
				t.Fatal(err)
			}
			if c.ledPlay.Load() || c.ledSolid.Load() || len(ind.states) != 2 || ind.states[1] != "paused" {
				t.Fatal("animator owns paused frame")
			}
		})
	}
}
