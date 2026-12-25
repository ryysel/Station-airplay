package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync/atomic"
	"testing"
	"time"
)

// Luna keeps one pending claim per invocation. Fetching idle or a new ID
// invalidates it, even if the previous event is still in our control loop.
func TestVoiceClaimPrecedesNextPoll(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	var poll, claims atomic.Int32
	var pending atomic.Int32
	events := []speechEvent{
		{Phase: "listening", Final: true, RequestID: "1", Transcript: "Алиса, пауза!"},
		{Phase: "idle"},
		{Phase: "busy", Final: true, RequestID: "2", Transcript: "следующая песня"},
		{Phase: "idle"},
	}
	host := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/speech/next":
			n := poll.Add(1)
			if n > int32(len(events)) {
				select {
				case <-ctx.Done():
				case <-r.Context().Done():
				}
				return
			}
			pending.Store(n)
			_ = json.NewEncoder(w).Encode(events[n-1])
		case "/command/cancel":
			var claim struct {
				ID string `json:"request_id"`
			}
			n := claims.Add(1)
			if json.NewDecoder(r.Body).Decode(&claim) != nil || claim.ID != fmt.Sprint(n) || !pending.CompareAndSwap(n*2-1, 0) {
				http.Error(w, "expired", http.StatusConflict)
				return
			}
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer host.Close()
	defer cancel()
	api := &yamAPI{base: host.URL, tokenHeader: "X-Luna-Token", token: "fixture", client: host.Client()}
	c, r, _ := testControls()
	c.cfg = controlsConfig{Voice: true, Ducking: true}
	c.station = yamControlStation{api: api}
	c.receiver = &voiceGainProbe{mockReceiver: r, stop: cancel}
	if err := c.tick(ctx, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := runControlLoop(ctx, c, api, c.cfg, nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	if ctx.Err() != context.Canceled || claims.Load() != 2 || !reflect.DeepEqual(r.commands, []string{"Pause", "Next"}) {
		t.Fatalf("claims=%d remote=%v context=%v", claims.Load(), r.commands, ctx.Err())
	}
}

type voiceGainProbe struct {
	*mockReceiver
	stop     context.CancelFunc
	restored int
}

func (r *voiceGainProbe) Gain(ctx context.Context, percent, lease uint32) error {
	if percent == 20 {
		// Model a slow receiver while the next phase is already available.
		select {
		case <-time.After(60 * time.Millisecond):
		case <-ctx.Done():
			return ctx.Err()
		}
	} else {
		r.restored++
		if r.restored == 2 {
			r.stop()
		}
	}
	return nil
}

type voiceStation struct {
	*mockStation
	claims      int
	duringClaim func()
}

func (s *voiceStation) ClaimSpeech(ctx context.Context, id string) error {
	s.claims++
	if s.duringClaim != nil {
		s.duringClaim()
	}
	return s.mockStation.ClaimSpeech(ctx, id)
}

func TestVoiceTransportGuards(t *testing.T) {
	for _, tc := range []struct {
		name             string
		setup            func(*receiverState, *voiceStation)
		claims, commands int
	}{
		{"AP2 event channel", func(s *receiverState, _ *voiceStation) {
			s.Available = false
			*s = withControlStatus(*s, 1, true, s.Client)
		}, 1, 1},
		{"classic with DACP", func(s *receiverState, _ *voiceStation) { *s = withControlStatus(*s, 1, false, s.Client) }, 1, 1},
		{"classic without DACP", func(s *receiverState, _ *voiceStation) {
			s.Available = false
			*s = withControlStatus(*s, 1, false, s.Client)
		}, 0, 0},
		{"retained DACP", func(s *receiverState, _ *voiceStation) { *s = withControlStatus(*s, 1, false, "live") }, 0, 0},
		{"rejected", func(_ *receiverState, a *voiceStation) { a.fail = true }, 1, 0},
		{"new sender during claim", func(s *receiverState, a *voiceStation) { a.duringClaim = func() { s.Client = "other" } }, 1, 0},
		{"channel closed during claim", func(s *receiverState, a *voiceStation) { a.duringClaim = func() { s.Available = false } }, 1, 0},
		{"disconnect with retained DACP", func(s *receiverState, a *voiceStation) { a.duringClaim = func() { s.Active = false } }, 1, 0},
		{"transport changes during claim", func(s *receiverState, a *voiceStation) { a.duringClaim = func() { s.Connected = true } }, 1, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, r, m := testControls()
			s := &voiceStation{mockStation: m}
			c.station = s
			c.cfg = controlsConfig{Voice: true}
			tc.setup(&r.s, s)
			ctx, now := context.Background(), time.Now()
			if err := c.tick(ctx, now); err != nil {
				t.Fatal(err)
			}
			e := speechEvent{Phase: "listening", Final: true, RequestID: "fresh", Transcript: "следующая песня"}
			err := c.speech(ctx, e, now)
			_ = c.speech(ctx, e, now)
			if s.claims != tc.claims || len(r.commands) != tc.commands || (tc.commands == 1 && (r.commands[0] != "Next" || err != nil)) {
				t.Fatalf("claims=%d commands=%v err=%v", s.claims, r.commands, err)
			}
		})
	}
}

type failedSpeechGain struct{ *mockReceiver }

func (failedSpeechGain) Gain(context.Context, uint32, uint32) error {
	return errors.New("gain unavailable")
}

func TestVoiceIndependentOfGain(t *testing.T) {
	c, r, _ := testControls()
	c.receiver = failedSpeechGain{r}
	ctx, now := context.Background(), time.Now()
	if err := c.tick(ctx, now); err != nil {
		t.Fatal(err)
	}
	e := speechEvent{Phase: "busy", RequestID: "one", Final: true, Transcript: "пауза"}
	err := c.speech(ctx, e, now)
	if err == nil || len(r.commands) != 1 || r.commands[0] != "Pause" {
		t.Fatal(err, r.commands)
	}
}

func TestVoiceFinalDoesNotFollowSenderChange(t *testing.T) {
	c, r, m := testControls()
	s := &voiceStation{mockStation: m}
	c.station = s
	ctx, now := context.Background(), time.Now()
	if err := c.tick(ctx, now); err != nil {
		t.Fatal(err)
	}
	e := speechEvent{Phase: "busy", RequestID: "one", Final: true, Transcript: "следующая песня"}
	r.s.Client = "other"
	if err := c.speech(ctx, e, now); err == nil {
		t.Fatal("missed handover")
	}
	if err := c.tick(ctx, now); err != nil {
		t.Fatal(err)
	}
	if err := c.speech(ctx, e, now); err != nil {
		t.Fatal(err)
	}
	if s.claims != 0 || len(r.commands) != 0 {
		t.Fatal("final followed new sender")
	}
	e.RequestID = "two"
	if err := c.speech(ctx, e, now); err != nil || s.claims != 1 || len(r.commands) != 1 {
		t.Fatal(err, s.claims, r.commands)
	}
}
