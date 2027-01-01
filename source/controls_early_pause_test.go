package main

import (
	"context"
	"testing"
	"time"
)

func TestEarlyNativePauseRequiresLiveVoiceSender(t *testing.T) {
	for _, mode := range []string{"ap2", "dacp", "other-client", "no-remote", "offline", "inactive"} {
		t.Run(mode, func(t *testing.T) {
			c, r, m := testControls()
			c.cfg.NativePlayer = true
			p := &mockPauser{}
			c.native = p
			ctx, now := context.Background(), time.Now()
			if err := c.tick(ctx, now); err != nil {
				t.Fatal(err)
			}
			st := &voiceStation{mockStation: m}
			c.station = st
			st.duringClaim = func() {
				if p.pauseNowCount() != 1 {
					t.Error("early pause must precede the claim")
				}
			}
			switch mode {
			case "ap2":
				r.s.Connected = true
			case "other-client":
				r.s.Client = "new"
			case "no-remote":
				r.s.Available = false
			case "offline":
				r.fail = true
			case "inactive":
				r.s.Active = false
			}
			e := speechEvent{Phase: "recognition", Final: true, RequestID: "one", Transcript: "дальше"}
			err := c.speech(ctx, e, now)
			r.s.Client = c.client
			r.s.Available = true
			r.s.Active = true
			r.fail = false
			if again := c.speech(ctx, e, now); again != nil {
				t.Fatal(again)
			}
			if mode == "ap2" || mode == "dacp" {
				if err != nil || st.claims != 1 || p.pauseNowCount() != 1 || len(r.commands) != 1 || r.commands[0] != "Next" {
					t.Fatal(err, st.claims, p.pauseNowCount(), r.commands)
				}
			} else if err == nil || st.claims != 0 || p.pauseNowCount() != 0 || len(r.commands) != 0 {
				t.Fatal(err, st.claims, p.pauseNowCount(), r.commands)
			}
		})
	}
}
