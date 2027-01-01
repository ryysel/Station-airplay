package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestMangoSpeechBudget(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/speech/next" || r.Header.Get("X-Test") != "test" {
			http.Error(w, "bad request", 400)
			return
		}
		select {
		case <-r.Context().Done():
			return
		case <-time.After(1350 * time.Millisecond):
			_, _ = w.Write([]byte(`{"phase":"listening"}`))
		}
	}))
	defer srv.Close()
	a := yamAPI{base: srv.URL, tokenHeader: "X-Test", token: "test", client: &http.Client{Timeout: 1200 * time.Millisecond}, slowClient: &http.Client{Timeout: 30 * time.Second}}
	ctx := context.Background()
	if e, err := a.nextSpeech(ctx, "mango"); err != nil || e == nil || e.Phase != "listening" {
		t.Fatal("lost delayed response", e, err)
	}
	if e, err := a.nextSpeech(ctx, "other"); e != nil || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("changed normal timeout", e, err)
	}
	if a.client.Timeout != 1200*time.Millisecond || a.slowClient.Timeout != 30*time.Second {
		t.Fatal("mutated shared client")
	}
	stop, cancel := context.WithCancel(ctx)
	cancel()
	if e, err := a.nextSpeech(stop, "mango"); e != nil || !errors.Is(err, context.Canceled) {
		t.Fatal(e, err)
	}
}

func TestMangoSpeechMissingSnapshot(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("null"))
	}))
	defer srv.Close()
	a := yamAPI{base: srv.URL, tokenHeader: "X-Test", client: srv.Client()}
	if e, err := a.nextSpeech(context.Background(), "mango"); err != nil || e == nil || e.Phase != "unavailable" {
		t.Fatal("stale idle after missing IOHub snapshot", e, err)
	}
	if e, err := a.nextSpeech(context.Background(), "other"); err != nil || e != nil {
		t.Fatal("changed normal idle poll", e, err)
	}
}

func TestMangoSpeechTimeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(3200 * time.Millisecond):
			_, _ = w.Write([]byte(`{"phase":"idle"}`))
		}
	}))
	defer srv.Close()
	a := yamAPI{base: srv.URL, tokenHeader: "X-Test", client: &http.Client{Timeout: 1200 * time.Millisecond}, slowClient: &http.Client{Timeout: 30 * time.Second}}
	start := time.Now()
	e, err := a.nextSpeech(context.Background(), "mango")
	if e != nil || !errors.Is(err, context.DeadlineExceeded) || time.Since(start) < 2250*time.Millisecond {
		t.Fatal(e, err)
	}
}
