package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

type leaseProbe struct {
	*mockStation
	held bool
}

func (p *leaseProbe) Indicate(context.Context, string, uint8) error { p.held = true; return nil }
func (p *leaseProbe) Release(context.Context) error                 { p.held = false; return nil }

func TestOfflineSessionReleasesRingAndStopsCommands(t *testing.T) {
	c, r, s := testControls()
	lease := &leaseProbe{mockStation: s}
	c.station = lease
	c.playbackLock = &playbackLock{path: filepath.Join(t.TempDir(), "playback.lock")}
	defer c.playbackLock.release()
	now, ctx := time.Now(), context.Background()
	if err := c.tick(ctx, now); err != nil || !lease.held || c.playbackLock.file == nil {
		t.Fatal(err)
	}
	r.fail = true
	native := &mockPauser{}
	c.cfg.NativePlayer, c.native, c.nativeArmUntil = true, native, now.Add(time.Minute)
	for _, sec := range []int{1, 2, 3, 6, 12} {
		_ = c.tick(ctx, now.Add(time.Duration(sec)*time.Second))
	}
	if c.active || c.audioActive || c.volumeReady || c.haveState || lease.held || c.playbackLock.file != nil || native.pauseCount() != 0 {
		t.Fatal("offline session retained controls")
	}
	_ = c.speech(ctx, speechEvent{Phase: "speaking"}, now.Add(13*time.Second))
	if len(r.gains) != 0 {
		t.Fatal("renewed gain on disconnected session")
	}
	r.fail = false
	_ = c.speech(ctx, speechEvent{Phase: "idle"}, now.Add(14*time.Second))
	if err := c.tick(ctx, now.Add(15*time.Second)); err != nil || !c.active || !lease.held {
		t.Fatal("did not recover", err)
	}
}

func TestDuckRetryBudget(t *testing.T) {
	c, _, _ := testControls()
	start := time.Now()
	c.duckUntil = start.Add(4 * time.Second)
	for _, elapsed := range []time.Duration{0, 700 * time.Millisecond, 2100 * time.Millisecond, 3800 * time.Millisecond} {
		delay := c.nextTickDelay(250*time.Millisecond, 5, start, start.Add(elapsed))
		if delay <= 0 || delay > 2*time.Second || elapsed+delay > 4*time.Second {
			t.Fatalf("%v + %v", elapsed, delay)
		}
	}
}

func TestClassicLiveIdentityAndMissingStatus(t *testing.T) {
	c, r, s := testControls()
	r.s = withControlStatus(r.s, 1, false, "live")
	if r.s.Client != "live" || !r.s.Classic || r.s.Available {
		t.Fatal("used previous sender", r.s)
	}
	s.v = 0
	r.s.DB = percentDB(95)
	now, ctx := time.Now(), context.Background()
	if err := c.tick(ctx, now); err != nil {
		t.Fatal(err)
	}
	r.s.Classic = false
	r.s.DB = percentDB(90)
	if err := c.tick(ctx, now.Add(time.Second)); err != nil || len(s.sets) != 0 {
		t.Fatal(err, s.sets)
	}
}

func TestDirectMixerFallbackAndMute(t *testing.T) {
	if volumeMatches(5, 0) || !volumeMatches(0, 0) {
		t.Fatal("mute must be exact")
	}
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	if err := os.WriteFile(filepath.Join(dir, "amixer"), []byte("#!/bin/sh\nexit 0\n"), 0700); err != nil {
		t.Fatal(err)
	}
	host, _, sets := lunaVolumeHost(t, 5)
	v, err := newLunaControlVolume(lunaVolumeAPI(t, host), true)
	if err != nil {
		t.Fatal(err)
	}
	if actual, err := v.SetVolume(context.Background(), 0); err != nil || actual != 0 || sets.Load() != 1 {
		t.Fatal(actual, err, sets.Load())
	}
}

func TestSpeechClosesBothAnimationGates(t *testing.T) {
	for _, phase := range []string{"listening", "speaking", "unknown"} {
		c, _, s := testControls()
		lease := &leaseProbe{mockStation: s, held: true}
		c.station = lease
		c.active = true
		c.ledPlay.Store(true)
		c.ledSolid.Store(true)
		if err := c.speech(context.Background(), speechEvent{Phase: phase}, time.Now()); err != nil {
			t.Fatal(err)
		}
		if lease.held || c.ledPlay.Load() || c.ledSolid.Load() {
			t.Fatal("writer still active during", phase)
		}
	}
}
