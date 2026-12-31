package main

import (
	"context"
	"errors"
	"os"
	"syscall"
	"time"
)

// Full Music observes this POSIX write lock with F_GETLK. The file may
// outlive the receiver; the kernel releases ownership even after SIGKILL.
// Full Music treats a whole-file lock (including older releases) as
// AirPlay owning the display. A one-byte write lock still excludes the
// whole-file read probe, but explicitly leaves the Station 2 display free.
type playbackLock struct {
	externalDisplay bool
	path            string
	file            *os.File
}

func (l *playbackLock) acquire() error {
	if l == nil || l.file != nil {
		return nil
	}
	f, err := os.OpenFile(l.path, os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return err
	}
	lock := syscall.Flock_t{Type: syscall.F_WRLCK}
	if l.externalDisplay {
		lock.Len = 1
	}
	err = syscall.FcntlFlock(f.Fd(), syscall.F_SETLK, &lock)
	if err != nil {
		f.Close()
		return err
	}
	l.file = f
	return nil
}

func (l *playbackLock) release() {
	if l != nil && l.file != nil {
		l.file.Close()
		l.file = nil
	}
}

func (c *sharedController) playbackHandoff(ctx context.Context, s receiverState, now time.Time) error {
	// An attached phone (or retained remote metadata) alone isn't playing.
	// Paused/Stopped also disambiguate the receiver's trailing Active window.
	if !s.Active || s.PlayerState == "Paused" || s.PlayerState == "Stopped" {
		c.playbackLock.release()
		c.playbackPausedNative = false
		c.playbackRetryAt = time.Time{}
		return nil
	}
	lockErr := c.playbackLock.acquire()
	if !c.cfg.NativePlayer || c.native == nil || c.playbackPausedNative || now.Before(c.playbackRetryAt) {
		return lockErr
	}
	if c.nativeLive && (c.buttonSupp != nil || !c.nativeArmUntil.IsZero()) {
		c.playbackPausedNative = true
		return lockErr // The button or voice transport already sent the explicit pause.
	}
	started := time.Now()
	err := c.native.Pause(ctx)
	if c.device.Model == "mango" {
		aliceButtonDebug("native: playback pause submitted=%t ms=%d", err == nil, time.Since(started).Milliseconds())
	}
	c.native.Stop() // Release the CLI, even if the request timed out. Never resume playback.
	if err != nil {
		c.playbackRetryAt = now.Add(3 * time.Second)
	} else {
		c.playbackPausedNative = true
	}
	return errors.Join(lockErr, err)
}
