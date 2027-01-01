package main

import (
	"slices"
	"testing"
	"time"
)

func TestLavaPanelSwitchAndRestore(t *testing.T) {
	off := false
	tap := newSpectrumTap(t.TempDir())
	c := sharedController{device: yamDevice{Model: "yandexstation_2"}, spectrum: tap}
	cfg := controlsConfig{LEDs: true, Spectrum: &off, SpectrumMode: "lava"}
	if !cfg.useSpectrum() {
		t.Fatal("missing PCM")
	}
	if err := c.applyPanelSettings(cfg); err != nil {
		t.Fatal(err)
	}
	if tap.lava == nil || !tap.lavaPanel || tap.eqMode {
		t.Fatal("lava mode inactive")
	}
	f := tap.frame(89, 200)
	if len(f) != 89 || f[0] == "#000000" {
		t.Fatal("missing panel frame")
	}
	cfg.SpectrumMode = "eq"
	if err := c.applyPanelSettings(cfg); err != nil || !tap.eqMode || tap.lava != nil {
		t.Fatal("eq", err)
	}
	cfg.SpectrumMode = "palette"
	if err := c.applyPanelSettings(cfg); err != nil || tap.eqMode || tap.lava != nil || cfg.useSpectrum() {
		t.Fatal("palette", err)
	}
}

func TestLavaFrames(t *testing.T) {
	start := time.Unix(1, 0)
	for _, n := range []int{1, 3, 6, 7, 24, 89} {
		var a lavaAnimator
		var bands [8]float64
		gain := [3]float64{1, 1, 1}
		first := a.frame(start, bands, n, n == 89, gain, 1, 1)
		changed := false
		for i := 1; i <= 50; i++ {
			bands[i%8] = 1
			f := a.frame(start.Add(time.Duration(i)*50*time.Millisecond), bands, n, n == 89, gain, 1, 1)
			if len(f) != n {
				t.Fatal("frame size", n)
			}
			for _, color := range f {
				if _, _, _, ok := parseLedColor(color); !ok {
					t.Fatal(color)
				}
			}
			changed = changed || !slices.Equal(f, first)
		}
		if !changed {
			t.Fatal("static lava", n)
		}
	}
}

func TestLavaConcurrentModeSwitch(t *testing.T) {
	tap := newSpectrumTap(t.TempDir())
	d := yamDevice{Model: "yandexstation_2"}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 100; i++ {
			tap.frame(89, 180)
		}
	}()
	for i := 0; i < 20; i++ {
		for _, mode := range []string{"lava", "eq", "palette"} {
			if err := configureSpectrum(d, controlsConfig{LEDs: true, SpectrumMode: mode}, tap); err != nil {
				t.Fatal(err)
			}
			if len(tap.frame(89, 100)) != 89 {
				t.Fatal(mode)
			}
		}
	}
	<-done
}
