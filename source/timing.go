package main

import "errors"

const (
	timingSynchronized = "synchronized"
	timingFastAudio    = "fast_audio"
)

func (c *controlsConfig) validateTiming() error {
	if c.TimingMode != "" && c.TimingMode != timingSynchronized && c.TimingMode != timingFastAudio {
		return errors.New("timing_mode must be synchronized or fast_audio")
	}
	return nil
}

// profileWithTiming copies an explicitly configured mode onto this invocation.
// A nil config preserves an already selected mode when controls fall back to
// audio-only. Old files without the key keep the fast-audio default without a
// rewrite, so an upgrade never needs to reset the owner's other settings.
func profileWithTiming(p stationProfile, c *controlsConfig) stationProfile {
	if c != nil {
		p.timingMode = c.TimingMode
	}
	if p.timingMode == "" {
		p.timingMode = timingFastAudio
	}
	return p
}

func (p stationProfile) latencyOffset() float64 {
	if p.timingMode == timingSynchronized {
		return 0
	}
	// On Street a 359 ms sender stall drained the 250 ms reserve.
	// Keep 650 ms with a 1.75 s sender, ahead of the fixed 100 ms
	// backend. Do not enlarge the shared 160 ms hardware buffer.
	if len(p.models) == 1 && p.models[0] == "mango" {
		return -1.1
	}
	return -1.7
}
