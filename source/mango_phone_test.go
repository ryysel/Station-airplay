package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestMangoSlowSpeechClaim(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/command/cancel" || r.Method != "POST" {
			t.Error("unexpected endpoint")
		}
		calls.Add(1)
		select {
		case <-time.After(1380 * time.Millisecond):
			w.WriteHeader(http.StatusNoContent)
		case <-r.Context().Done():
		}
	}))
	defer server.Close()
	api := &yamAPI{base: server.URL, tokenHeader: "X-Fixture", client: &http.Client{Timeout: 1200 * time.Millisecond}, slowClient: server.Client()}
	c, r, _ := testControls()
	c.device.Model = "mango"
	c.cfg = controlsConfig{Voice: true, NativePlayer: true}
	c.station = yamControlStation{api: api, model: c.device.Model}
	p := &mockPauser{}
	c.native = p
	r.s.Connected = true
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	now := time.Now()
	if err := c.tick(ctx, now); err != nil {
		t.Fatal(err)
	}
	e := speechEvent{Phase: "listening", RequestID: "fixture", Final: true, Transcript: "pause"}
	if err := c.speech(ctx, e, now); err != nil {
		t.Fatal(err)
	}
	if err := c.speech(ctx, e, now); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 1 || len(r.commands) != 1 || r.commands[0] != "Pause" || p.pauseNowCount() != 1 || api.client.Timeout != 1200*time.Millisecond {
		t.Fatal(calls.Load(), r.commands, p.pauseNowCount())
	}
}

func TestMangoPhoneBuffer(t *testing.T) {
	if remain := 1.75 + mangoProfile.latencyOffset(); remain < 0.6 || remain > 0.8 {
		t.Fatalf("Street playout headroom %.2fs", remain)
	}
	if profileWithTiming(mangoProfile, &controlsConfig{TimingMode: timingSynchronized}).latencyOffset() != 0 {
		t.Fatal("sync changed")
	}
}

func TestMangoPhoneSharedControls(t *testing.T) {
	c, r, s := testControls()
	c.device.Model = "mango"
	c.cfg = controlsConfig{NativePlayer: true, NativeVolume: true, Voice: true}
	c.volumeStep = 5
	p := &mockPauser{}
	c.native = p
	ctx := context.Background()
	now := time.Now()
	tick := func() {
		t.Helper()
		now = now.Add(600 * time.Millisecond)
		if err := c.tick(ctx, now); err != nil {
			t.Fatal(err)
		}
	}
	r.s.Connected = true
	r.s.Active = false
	s.v = 25
	r.s.DB = percentDB(95)
	tick()
	if p.pauseCount() != 0 || len(s.sets) != 0 || len(r.volumes) != 1 || r.volumes[0] != percentDB(25) {
		t.Fatal("attach changed station")
	}
	r.s.DB = percentDB(25)
	r.s.Active = true
	tick()
	if p.pauseCount() != 1 || len(s.sets) != 0 {
		t.Fatal("missing handover")
	}
	r.s.DB = percentDB(40)
	tick()
	if len(s.sets) != 1 || s.sets[0] != 40 {
		t.Fatal(s.sets)
	}
	s.v = 50
	tick()
	tick()
	if len(r.volumes) != 2 || r.volumes[1] != percentDB(50) {
		t.Fatal(r.volumes)
	}
	r.s.DB = percentDB(50)
	tick()
	r.s.DB = -144
	tick()
	if len(s.sets) != 2 || s.sets[1] != 0 {
		t.Fatal(s.sets)
	}
	e := speechEvent{Phase: "listening", RequestID: "a", Final: true, Transcript: "next"}
	if err := c.speech(ctx, e, now); err != nil {
		t.Fatal(err)
	}
	if p.pauseNowCount() != 1 || p.pauseCount() != 2 || len(r.commands) != 1 || r.commands[0] != "Next" {
		t.Fatal("missing early/confirmed pause")
	}
	if err := c.speech(ctx, speechEvent{Phase: "idle"}, now); err != nil {
		t.Fatal(err)
	}
	tick()
	if p.pauseCount() != 3 {
		t.Fatal("late stock start was not caught")
	}
	r.s = receiverState{DB: -144}
	tick()
	if !c.nativeArmUntil.IsZero() || len(s.sets) != 2 {
		t.Fatal("disconnect retained handover")
	}
}

func TestMangoRejectsUnclaimedVoice(t *testing.T) {
	for _, code := range []int{403, 409, 500} {
		var calls atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls.Add(1); http.Error(w, "private details", code) }))
		api := &yamAPI{base: server.URL, tokenHeader: "X-Fixture", client: server.Client(), slowClient: server.Client()}
		c, r, _ := testControls()
		c.device.Model = "mango"
		c.cfg = controlsConfig{Voice: true}
		c.station = yamControlStation{api: api, model: c.device.Model}
		r.s.Connected = true
		now := time.Now()
		ctx := context.Background()
		if err := c.tick(ctx, now); err != nil {
			t.Fatal(err)
		}
		e := speechEvent{Phase: "listening", RequestID: "b", Final: true, Transcript: "pause"}
		err := c.speech(ctx, e, now)
		if err == nil || err.Error() != "speech claim failed" || calls.Load() != 1 || len(r.commands) != 0 {
			t.Fatal("must fail closed")
		}
		stop, cancel := context.WithCancel(ctx)
		cancel()
		if err := c.station.ClaimSpeech(stop, "c"); !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
		server.Close()
	}
}
