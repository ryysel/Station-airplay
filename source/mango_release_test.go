package main

import (
	"context"
	"errors"
	"testing"
	"time"
)

type mangoStation struct {
	*mockStation
	failOff bool
}

func (s *mangoStation) Off(ctx context.Context) error {
	if s.failOff {
		return errors.New("release unavailable")
	}
	return s.mockStation.Off(ctx)
}

func TestMangoRelease(t *testing.T) {
	for _, event := range []string{"disconnect", "offline", "listening", "unavailable", "off-failed"} {
		t.Run(event, func(t *testing.T) {
			c, r, m := testControls()
			ctx, now := context.Background(), time.Now()
			s := &mangoStation{mockStation: m}
			c.device.Model = "mango"
			c.station = s
			c.cfg.NativeVolume = false
			if err := c.tick(ctx, now); err != nil || len(s.frames) != 1 {
				t.Fatal("missing initial frame", err)
			}
			c.ledPlay.Store(true)
			c.ledSolid.Store(true)
			switch event {
			case "offline":
				r.fail = true
				// A single timeout should retain the frame while cached state is fresh.
				for _, sec := range []int{1, 2} {
					if err := c.tick(ctx, now.Add(time.Duration(sec)*time.Second)); err != nil || s.off != 0 || !c.ledOwned {
						t.Fatal("dropped a live session on a transient timeout", err)
					}
				}
				s.failOff = true
				expired := now.Add(receiverStateCacheLimit + time.Second)
				if c.tick(ctx, expired) == nil || !c.ledOwned || c.haveState || c.active {
					t.Fatal("offline release failed without retaining ownership")
				}
				s.failOff = false
				if c.tick(ctx, expired.Add(time.Second)) == nil {
					t.Fatal("lost receiver error on retry")
				}
				r.fail = false
			case "listening", "unavailable":
				if err := c.speech(ctx, speechEvent{Phase: event}, now); err != nil {
					t.Fatal(err)
				}
			case "disconnect", "off-failed":
				r.s = receiverState{}
				s.failOff = event == "off-failed"
				err := c.tick(ctx, now.Add(time.Second))
				if s.failOff {
					if err == nil || !c.ledOwned {
						t.Fatal("lost ownership after failed release")
					}
					s.failOff = false
					err = c.tick(ctx, now.Add(2*time.Second))
				}
				if err != nil {
					t.Fatal(err)
				}
			}
			if s.off != 1 || c.ledPlay.Load() || c.ledSolid.Load() || c.ledOwned || c.output.snapshot(time.Now()).State != "released" {
				t.Fatalf("stale frame: off=%d owned=%v", s.off, c.ledOwned)
			}
			r.s = receiverState{}
			_ = c.tick(ctx, now.Add(3*time.Second))
			c.close(ctx)
			if s.off != 1 {
				t.Fatal("cleared a subsequent owner's frame")
			}
		})
	}
}

func TestMangoReleaseAcknowledgedAnimation(t *testing.T) {
	c, r, m := testControls()
	c.device.Model = "mango"
	r.s = receiverState{}
	ctx := context.Background()
	if err := c.writeLEDColors(ctx, []string{"#08010F"}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		if e := c.tick(ctx, time.Now()); e != nil {
			t.Fatal(e)
		}
	}
	if m.off != 1 || c.output.held() {
		t.Fatal("unreleased animation or duplicate off")
	}
}

func TestMangoReleaseWaitsForFinalWrite(t *testing.T) {
	c, r, m := testControls()
	ctx, now := context.Background(), time.Now()
	c.device.Model = "mango"
	if e := c.tick(ctx, now); e != nil {
		t.Fatal(e)
	}
	r.s = receiverState{}
	c.ledMu.Lock()
	done := make(chan error, 1)
	go func() { done <- c.tick(ctx, now.Add(time.Second)) }()
	select {
	case <-done:
		c.ledMu.Unlock()
		t.Fatal("Off bypassed the animator lock")
	case <-time.After(35 * time.Millisecond):
	}
	if e := c.writeLEDColors(ctx, []string{"#08010F"}); e != nil {
		t.Error(e)
	}
	c.ledMu.Unlock()
	select {
	case err := <-done:
		if err != nil || m.off != 1 || c.output.snapshot(time.Now()).State != "released" {
			t.Fatal("last frame survived", err)
		}
	case <-time.After(time.Second):
		t.Fatal("release deadlocked")
	}
}
