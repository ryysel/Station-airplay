package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestMangoAnimatorRetry(t *testing.T) {
	for _, scenario := range []string{"timeout", "repeated", "speech", "preview", "cancel"} {
		t.Run(scenario, func(t *testing.T) {
			var calls, offs atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/led/off" {
					offs.Add(1)
					return
				}
				if r.URL.Path != "/led" {
					t.Errorf("path %s", r.URL.Path)
					return
				}
				n := calls.Add(1)
				if n == 1 {
					time.Sleep(180 * time.Millisecond)
					return
				} // frame accepted, reply lost
				if scenario == "repeated" && n <= 4 {
					http.Error(w, "unavailable", 503)
				}
			}))
			defer srv.Close()
			client := srv.Client()
			client.Timeout = 90 * time.Millisecond
			c, _, _ := testControls()
			c.device.Model = "mango"
			c.station = yamControlStation{api: &yamAPI{base: srv.URL, tokenHeader: "X-Test", client: client}}
			c.spectrum = &spectrumTap{haveCoverColor: true, coverColor: [3]float64{1, .4, .5}}
			c.ledSolid.Store(true)
			if scenario == "preview" {
				c.preview = &ledPreview{}
			}
			ctx, cancel := context.WithCancel(context.Background())
			done := make(chan struct{})
			go func() { defer close(done); runSpectrumLEDs(ctx, c, c.spectrum, 200) }()
			defer func() { cancel(); <-done }()
			wait := func(state string) {
				deadline := time.Now().Add(5 * time.Second)
				for time.Now().Before(deadline) {
					if c.output.snapshot(time.Now()).State == state {
						return
					}
					select {
					case <-done:
						t.Fatal("animator exited after a failed frame")
					case <-time.After(5 * time.Millisecond):
					}
				}
				t.Fatal("no state", state, calls.Load())
			}
			wait("error")
			switch scenario {
			case "speech":
				if err := c.speech(ctx, speechEvent{Phase: "listening"}, time.Now()); err != nil {
					t.Fatal(err)
				}
				time.Sleep(260 * time.Millisecond)
				if calls.Load() != 1 || offs.Load() != 1 || c.output.snapshot(time.Now()).State != "released" {
					t.Fatal("late repaint or missing release", calls.Load(), offs.Load())
				}
				return
			case "cancel":
				cancel()
				select {
				case <-done:
				case <-time.After(300 * time.Millisecond):
					t.Fatal("blocked on retry")
				}
				if calls.Load() != 1 {
					t.Fatal("late write")
				}
				return
			case "preview":
				c.preview.mu.Lock()
				c.preview.drawn = true
				c.preview.mu.Unlock()
				time.Sleep(250 * time.Millisecond)
				if calls.Load() != 1 {
					t.Fatal("painted over preview")
				}
				c.preview.mu.Lock()
				c.preview.drawn = false
				c.preview.mu.Unlock()
			case "repeated":
				time.Sleep(500 * time.Millisecond)
				if calls.Load() > 3 {
					t.Fatal("unbounded retry", calls.Load())
				}
			}
			wait("sent")
			if calls.Load() < 2 || c.output.snapshot(time.Now()).Error != "" {
				t.Fatal("did not recover")
			}
			if err := c.releaseMango(ctx); err != nil || offs.Load() != 1 {
				t.Fatal("release", err)
			}
		})
	}
}
