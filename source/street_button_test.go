package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func streetFixture(t *testing.T, modern bool) (*sharedController, *mockReceiver, *mockPauser, time.Time) {
	t.Helper()
	c, r, _ := testControls()
	c.device.Model = "mango"
	c.cfg = controlsConfig{NativePlayer: true, streetButton: true}
	c.buttonCadence = 5 * time.Millisecond
	p := &mockPauser{}
	c.native = p
	r.s.Connected = modern
	r.s.Classic = !modern
	r.s.PlayerState = "Playing"
	now := time.Now()
	if err := c.tick(context.Background(), now); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.releaseNative)
	return c, r, p, now
}

func TestStreetTogglesWhilePlayingAndPaused(t *testing.T) {
	for _, modern := range []bool{true, false} {
		c, r, p, now := streetFixture(t, modern)
		ctx := context.Background()
		if c.streetSession.Load() == nil {
			t.Fatal("missing session")
		}
		for i := 1; i <= 2; i++ {
			now = now.Add(30 * time.Millisecond)
			click := streetClick{c.streetSession.Load(), now.UnixMilli()}
			for j := 0; j < 2; j++ {
				if err := c.streetPress(ctx, click, now); err != nil {
					t.Fatal(err)
				}
			}
			if len(r.commands) != i || r.commands[i-1] != "PlayPause" || c.buttonSupp == nil {
				t.Fatal(r.commands)
			}
			r.s.Active = false
			r.s.PlayerState = "Paused"
			if err := c.tick(ctx, now); err != nil {
				t.Fatal(err)
			}
		}
		deadline := time.Now().Add(time.Second)
		for p.pauseNowCount() < 3 && time.Now().Before(deadline) {
			time.Sleep(time.Millisecond)
		}
		if p.pauseNowCount() < 3 {
			t.Fatal("no refresh to catch delayed native start")
		}
		r.s = receiverState{DB: -144}
		if err := c.tick(ctx, now); err != nil {
			t.Fatal(err)
		}
		if c.streetSession.Load() != nil || c.buttonSupp != nil {
			t.Fatal("suppression outlived session")
		}
	}
}

func TestStreetIgnoresRetainedAndLatePresses(t *testing.T) {
	c, r, p, now := streetFixture(t, true)
	ctx := context.Background()
	press := streetClick{c.streetSession.Load(), now.UnixMilli()}
	if err := c.streetPress(ctx, press, now.Add(2*time.Second)); err != nil {
		t.Fatal(err)
	}
	r.s.Client = "other"
	if err := c.streetPress(ctx, press, now); err != nil {
		t.Fatal(err)
	}
	r.s.Connected = false
	if err := c.tick(ctx, now); err != nil {
		t.Fatal(err)
	}
	if c.streetSession.Load() != nil {
		t.Fatal("retained DACP")
	}
	r.s.Client = "mock-sender"
	r.s.Connected = true
	if err := c.tick(ctx, now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := c.streetPress(ctx, press, now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if len(r.commands) > 0 || p.pauseNowCount() != 0 {
		t.Fatal("late press crossed session")
	}
}

func TestStreetPermissionAndPoll(t *testing.T) {
	var calls atomic.Int32
	done := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/runtime/fixture/media":
			_, _ = w.Write([]byte(`{"version":1,"native_player":true,"play_pause_button":true}`))
		case "/api/runtime/fixture/input/play-pause/next":
			var body struct {
				Epoch int64 `json:"epoch"`
			}
			if r.Method != "POST" || json.NewDecoder(r.Body).Decode(&body) != nil || body.Epoch == 0 {
				t.Error("wrong request")
			}
			if calls.Add(1) == 1 {
				_ = json.NewEncoder(w).Encode(body.Epoch + 10)
			} else {
				<-done
			}
		default:
			t.Error("unexpected route")
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	defer close(done)
	api := &yamAPI{base: server.URL + "/api/runtime/fixture", tokenHeader: "X-Fixture", client: server.Client(), slowClient: server.Client()}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	for _, model := range []string{"mango", "unknown"} {
		cfg := controlsConfig{NativePlayer: true}
		if err := controlsPreflight(ctx, api, yamDevice{Model: model}, &cfg); err != nil {
			t.Fatal(err)
		}
		if cfg.streetButton != (model == "mango") || cfg.AliceButton {
			t.Fatal("wrong keypad")
		}
	}
	c, r, _ := testControls()
	c.device.Model = "mango"
	c.cfg = controlsConfig{NativePlayer: true, streetButton: true}
	r.s.Connected = true
	out := make(chan streetClick, 1)
	go c.watchStreet(ctx, api, out)
	time.Sleep(25 * time.Millisecond)
	if calls.Load() != 0 {
		t.Fatal("idle poll")
	}
	c.streetAttach(r.s, time.Now())
	select {
	case click := <-out:
		if click.session != c.streetSession.Load() || click.released != click.session.epoch+10 {
			t.Fatal("wrong sender")
		}
	case <-ctx.Done():
		t.Fatal("missing press")
	}
}

func TestStreetLeaseReleasesOnDisconnectAndDoesNotPauseStock(t *testing.T) {
	c, r, p, now := streetFixture(t, true)
	c.cfg.streetFiltered = true
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	press := streetClick{c.streetSession.Load(), now.UnixMilli()}
	if err := c.streetPress(ctx, press, now); err != nil {
		t.Fatal(err)
	}
	if c.buttonSupp != nil || p.pauseNowCount() != 0 || len(r.commands) != 1 || r.commands[0] != "PlayPause" {
		t.Fatal("unexpected native intervention or toggle")
	}
	polling := make(chan struct{})
	released := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Epoch   int64
			Release bool
		}
		if json.NewDecoder(r.Body).Decode(&body) != nil || body.Epoch != press.session.epoch {
			t.Error("wrong epoch")
		}
		if body.Release {
			close(released)
			return
		}
		close(polling)
		select {
		case <-ctx.Done():
		case <-r.Context().Done():
		}
	}))
	defer server.Close()
	api := &yamAPI{base: server.URL, tokenHeader: "X-Fixture", client: server.Client()}
	stopped := make(chan struct{})
	go func() { defer close(stopped); c.watchStreet(ctx, api, make(chan streetClick)) }()
	select {
	case <-polling:
	case <-ctx.Done():
		t.Fatal("missing poll")
	}
	c.streetDetach()
	select {
	case <-released:
	case <-ctx.Done():
		t.Fatal("missing early release")
	}
	cancel()
	<-stopped
}
