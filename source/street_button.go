package main

import (
	"context"
	"errors"
	"time"
)

// Each attachment has its own poll epoch. An in-flight HTTP reply cannot
// toggle a replacement sender or a later attachment of the same phone.
type streetSession struct {
	client string
	modern bool
	epoch  int64
	live   context.Context
	cancel context.CancelFunc
}

type streetClick struct {
	session  *streetSession
	released int64
}

func (s *streetSession) matches(r receiverState) bool {
	return s != nil && r.Available && r.Client == s.client && r.Client != "" &&
		s.modern == r.Connected && (r.Connected || r.Classic)
}

func (c *sharedController) streetDetach() {
	if prev := c.streetSession.Swap(nil); prev != nil {
		prev.cancel()
		if c.buttonSupp != nil {
			c.releaseNative()
		}
	}
}

func (c *sharedController) streetAttach(r receiverState, now time.Time) {
	if !c.cfg.streetButton || c.device.Model != "mango" {
		return
	}
	previous := c.streetSession.Load()
	if previous.matches(r) {
		return
	}
	c.streetDetach()
	if r.Client != "" && r.Available && (r.Connected || r.Classic) {
		live, cancel := context.WithCancel(context.Background())
		c.streetSession.Store(&streetSession{r.Client, r.Connected, now.UnixMilli(), live, cancel})
	}
}

func (c *sharedController) watchStreet(ctx context.Context, api *yamAPI, out chan<- streetClick) {
	runtime := *api
	client := *api.client
	client.Timeout = 3 * time.Second
	runtime.client = &client
	const route = "/input/play-pause/next"
	var pending *streetSession
	release := func() {
		if pending == nil || !c.cfg.streetFiltered {
			return
		}
		stop, done := context.WithTimeout(context.Background(), 700*time.Millisecond)
		defer done()
		err := runtime.requestContext(stop, "POST", route, map[string]any{"epoch": pending.epoch, "release": true}, nil)
		aliceButtonDebug("street: keypad released=%t", err == nil)
		pending = nil
	}
	defer release()
	reported := false
	for ctx.Err() == nil {
		session := c.streetSession.Load()
		if pending != session {
			release()
		}
		if session == nil {
			select {
			case <-ctx.Done():
				return
			case <-time.After(150 * time.Millisecond):
				continue
			}
		}
		var released *int64
		pending = session
		poll, cancel := context.WithCancel(ctx)
		forget := context.AfterFunc(session.live, cancel)
		err := runtime.requestContext(poll, "POST", route, map[string]int64{"epoch": session.epoch}, &released)
		forget()
		cancel()
		if session.live.Err() != nil {
			continue
		}
		if err != nil {
			if !reported && ctx.Err() == nil {
				aliceButtonDebug("street: input poll failed")
			}
			reported = true
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Second):
				continue
			}
		}
		if !reported && released == nil {
			continue
		}
		if reported {
			aliceButtonDebug("street: input poll recovered")
			reported = false
		}
		if released != nil && session == c.streetSession.Load() {
			select {
			case out <- streetClick{session, *released}:
			case <-ctx.Done():
				return
			}
		}
	}
}

func (c *sharedController) streetPress(ctx context.Context, click streetClick, now time.Time) error {
	if !c.cfg.streetButton || c.device.Model != "mango" || !c.cfg.NativePlayer || c.native == nil ||
		click.session == nil || click.session != c.streetSession.Load() || click.released < click.session.epoch ||
		click.released <= c.streetLastRelease || click.released > now.UnixMilli() || now.UnixMilli()-click.released > 1500 {
		return nil
	}
	c.streetLastRelease = click.released
	// Refuse retained DACP properties and recheck after waiting in the control loop.
	r, err := c.receiver.State(ctx)
	if err != nil {
		return err
	}
	if !click.session.matches(r) || c.client != r.Client {
		aliceButtonDebug("street: sender changed, ignored")
		return nil
	}
	// Older Luna observes rather than filters the key. Only that version
	// needs repeated pauses to catch the vendor's delayed toggle.
	var nativeErr error
	if !c.cfg.streetFiltered {
		nativeErr = c.native.PauseNow()
		c.nativeLive = true
		c.startButtonSuppression(ctx, now.Add(aliceButtonPauseHold))
	}
	// AP2's Active can lag a flush and PlayerState may refer to another
	// stream. Let the live phone perform exactly one atomic toggle.
	err = c.receiver.Command(ctx, "PlayPause")
	aliceButtonDebug("street: PlayPause modern=%t dbus=%t filtered=%t", r.Connected, err == nil, c.cfg.streetFiltered)
	if err == nil {
		// This hint only affects local artwork and Classic's resume window.
		// Never use it to pick the next command.
		if r.Active && !now.Before(c.pausedUntil) && r.PlayerState != "Paused" {
			c.recordTransport("Pause", now)
		} else {
			c.recordTransport("Play", now)
		}
	}
	return errors.Join(nativeErr, err)
}
