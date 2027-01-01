package main

// Optional shared controls. All state belongs to this YAM service invocation;
// no log follower, personal paths, extra supervisor or global preload.
import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type controlsConfig struct {
	streetFiltered bool
	streetButton   bool // Runtime capability, independent of the Alice shortcut.
	configPath     string
	// DefaultsVersion records which release's defaults this file has already
	// been migrated through; missing means 2.1.4 or older.
	DefaultsVersion int `json:"defaults_version,omitempty"`
	// TimingMode is independent of shared-control capabilities. Empty means
	// fast_audio: use the profile-specific presentation offset.
	TimingMode         string           `json:"timing_mode,omitempty"`
	Equalizer          *equalizerConfig `json:"equalizer,omitempty"`
	SpectrumBlackFloor *float64         `json:"spectrum_black_floor,omitempty"`
	SpectrumBlackColor string           `json:"spectrum_black_color,omitempty"`
	SpectrumSaturation float64          `json:"spectrum_saturation,omitempty"`
	// Omitted keeps the LED spectrum on; false restores the solid indication
	// frames without opening a PCM tap or reading cover art.
	Spectrum           *bool           `json:"spectrum,omitempty"`
	SpectrumBrightness float64         `json:"spectrum_brightness,omitempty"`
	SpectrumGainR      float64         `json:"spectrum_gain_r,omitempty"`
	SpectrumGainG      float64         `json:"spectrum_gain_g,omitempty"`
	SpectrumGainB      float64         `json:"spectrum_gain_b,omitempty"`
	SpectrumPoints     *spectrumPoints `json:"spectrum_points,omitempty"`
	// "lava" animates coloured spots. Empty or "palette" is the
	// cover-following spectrum; "eq" paints the three audio bands as an
	// equalizer across the ring (bass, middle, treble).
	SpectrumMode        string       `json:"spectrum_mode,omitempty"`
	SpectrumEQBass      string       `json:"spectrum_eq_bass,omitempty"`
	SpectrumEQMid       string       `json:"spectrum_eq_mid,omitempty"`
	SpectrumEQHigh      string       `json:"spectrum_eq_high,omitempty"`
	SpectrumEQIntensity float64      `json:"spectrum_eq_intensity,omitempty"`
	LEDColorProfile     string       `json:"led_color_profile,omitempty"`
	Voice               bool         `json:"voice"`
	NativeVolume        bool         `json:"native_volume"`
	VolumeBackend       string       `json:"volume_backend,omitempty"`
	VolumeDependency    string       `json:"volume_dependency,omitempty"`
	Ducking             bool         `json:"ducking"`
	LEDs                bool         `json:"leds"`
	LEDLevel            uint8        `json:"led_level,omitempty"`
	NativePlayer        bool         `json:"native_player,omitempty"`
	AliceButton         bool         `json:"alice_button,omitempty"`
	ClockWaveStyle      string       `json:"clock_wave_style,omitempty"`
	ClockMode           string       `json:"clock_mode,omitempty"`
	ClockWaveSeconds    int          `json:"clock_wave_seconds,omitempty"`
	ClockTimeSeconds    int          `json:"clock_time_seconds,omitempty"`
	Group               *groupConfig `json:"group,omitempty"`
}

func (c *controlsConfig) useSpectrum() bool {
	if c == nil || !c.LEDs {
		return false
	}
	// Both effects use the spectrum renderer, so selecting either one
	// turns the animated path on regardless of the old "Спектр PCM" checkbox.
	return c.SpectrumMode == "lava" || c.SpectrumMode == "eq" || c.Spectrum == nil || *c.Spectrum
}

// volumeBackend values. An empty value means "luna when the runtime API is
// there, station-volume otherwise", so an existing device config keeps working
// after the package upgrade.
const (
	volumeBackendLuna    = "luna"
	volumeBackendPackage = "package"
)

func loadControls(path string) (*controlsConfig, error) {
	if path == "" {
		return nil, nil
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	d := json.NewDecoder(io.LimitReader(f, 16385))
	d.DisallowUnknownFields()
	var c controlsConfig
	c.configPath = path
	if err = d.Decode(&c); err != nil {
		return nil, err
	}
	if err = d.Decode(new(any)); err != io.EOF {
		return nil, errors.New("trailing control configuration")
	}
	if c.SpectrumBrightness < 0 || c.SpectrumBrightness > 2 {
		return nil, errors.New("spectrum_brightness must be between 0 and 2")
	}
	if err := c.validateTiming(); err != nil {
		return nil, err
	}
	if err := c.Equalizer.validate(); err != nil {
		return nil, err
	}
	if c.SpectrumBlackFloor != nil && (*c.SpectrumBlackFloor < 0 || *c.SpectrumBlackFloor > 0.3) {
		return nil, errors.New("spectrum_black_floor must be 0..0.3")
	}
	if c.SpectrumBlackColor != "" && !previewColor.MatchString(c.SpectrumBlackColor) {
		return nil, errors.New("spectrum_black_color must be #RRGGBB")
	}
	if err := c.SpectrumPoints.validate(); err != nil {
		return nil, err
	}
	if c.SpectrumSaturation < 0 || c.SpectrumSaturation > 2 || c.SpectrumSaturation > 0 && c.SpectrumSaturation < 1 {
		return nil, errors.New("spectrum_saturation must be 1..2 (0=model default)")
	}
	for _, gain := range []float64{c.SpectrumGainR, c.SpectrumGainG, c.SpectrumGainB} {
		if gain < 0 || gain > 4 {
			return nil, errors.New("spectrum_gain_r/g/b must be between 0 and 4")
		}
	}
	if c.LEDColorProfile != "" && c.LEDColorProfile != "red" && c.LEDColorProfile != "blue" {
		return nil, errors.New("led_color_profile must be red or blue")
	}
	if c.VolumeBackend != "" && c.VolumeBackend != volumeBackendLuna && c.VolumeBackend != volumeBackendPackage {
		return nil, errors.New("volume_backend must be luna or package")
	}
	if c.VolumeBackend == volumeBackendLuna && c.VolumeDependency != "" {
		return nil, errors.New("volume_dependency is only valid with volume_backend package")
	}
	if c.VolumeDependency != "" && (!c.NativeVolume || !validVolumeDependency(c.VolumeDependency)) {
		return nil, errors.New("volume_dependency requires native_volume and a simple runtime alias")
	}
	if err := c.validateClock(); err != nil {
		return nil, err
	}
	return &c, nil
}

// loadControlsOptional treats a missing configuration file as "controls
// disabled": the package ships --controls-config, so a host without the file
// must keep working as an audio-only receiver instead of failing to start.
func loadControlsOptional(path string) (*controlsConfig, error) {
	c, err := loadControls(path)
	if err != nil && errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	return c, err
}

type receiverState struct {
	Active, Available bool
	Classic           bool // Classic AirPlay ("AirPlay 1") principal connection
	Connected         bool // receiver-confirmed live AirPlay 2 event channel
	Client            string
	PlayerState       string
	DB                float64
}
type speechEvent struct {
	Phase           string `json:"phase"`
	RequestID       string `json:"request_id"`
	Transcript      string `json:"transcript"`
	Final           bool   `json:"final"`
	InitialSnapshot bool   `json:"initial_snapshot"`
}
type controlReceiver interface {
	State(context.Context) (receiverState, error)
	Command(context.Context, string) error
	Volume(context.Context, float64) error
	Gain(context.Context, uint32, uint32) error
}
type controlStation interface {
	GetVolume(context.Context) (float64, error)
	SetVolume(context.Context, int) (float64, error)
	Colors(context.Context, []string) error
	Off(context.Context) error
	ClaimSpeech(context.Context, string) error
}

// indicationStation is implemented where the ring is not a sysfs colour list.
// Station 2 exposes an 89x1 framebuffer, so the supervisor paints a whole
// frame instead of a list of per-LED colours.
type indicationStation interface {
	Indicate(context.Context, string, uint8) error
}

// ringReleaser is implemented where owning the ring means more than drawing a
// colour. Station 2 freezes the vendor LED thread, so it must be released
// explicitly; a black frame would leave the station dark instead of handing
// control back to its own indication.
type ringReleaser interface {
	Release(context.Context) error
}

func validDB(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0) && (v == -144 || v >= -30 && v <= 0)
}

// The station's percent scale is roughly linear in acoustic output, while the
// AirPlay sender's slider arrives as attenuation in dB. Mapping dB linearly to
// percent made the middle of the sender slider much quieter than the same
// position on the station. This curve lifts the middle while keeping both
// endpoints.
//
// The quantisation step is 6%. A 16-position AirPlay slider spans 100%, so a
// uniform step must be close to 100/16 = 6.25% for every notch to reach its own
// value: with 10% two neighbouring positions collapsed, with 5% the collapse
// moved to the next pair (reported on Mini as "no change between the 2nd and
// 3rd level"). 6% gives each of the 16 positions its own step.
const (
	volumeCurveExponent = 0.8
	volumeStepPercent   = 6
)

func quantizeVolumePercent(percent int) int {
	if percent <= 0 {
		return 0
	}
	step := int(math.Round(float64(percent)/volumeStepPercent)) * volumeStepPercent
	if step < 0 {
		step = 0
	}
	if step > 100 {
		step = 100
	}
	return step
}

func dbPercent(v float64) int {
	return dbPercentStep(v, volumeStepPercent)
}
func dbPercentStep(v float64, step int) int {
	if step <= 0 {
		step = volumeStepPercent
	}
	if v == -144 {
		return 0
	}
	x := (v + 30) / 30
	if x < 0 {
		x = 0
	}
	if x > 1 {
		x = 1
	}
	percent := math.Round(100 * math.Pow(x, volumeCurveExponent))
	stepped := int(math.Round(percent/float64(step))) * step
	if stepped > 100 {
		stepped = 100
	}
	return stepped
}
func percentDB(v int) float64 {
	if v <= 0 {
		return -144
	}
	x := math.Pow(float64(v)/100, 1/volumeCurveExponent)
	return x*30 - 30
}
func nativePercent(v float64) (int, error) {
	if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 || v > 100 {
		return 0, errors.New("invalid native volume")
	}
	// Station observations stay on the native 5% grid and are not rounded to
	// the sender step: publishing an observed 25% as 30% would raise the
	// station by one step on every session handoff.
	return int(math.Round(v/5)) * 5, nil
}

type sharedController struct {
	device                      yamDevice
	preview                     *ledPreview
	volumeStep                  int // Zero retains the historical sender step.
	cfg                         controlsConfig
	receiver                    controlReceiver
	station                     controlStation
	ledCount                    int
	active                      bool
	audioActive                 bool
	client                      string
	lastState                   receiverState
	lastStateAt                 time.Time
	haveState                   bool
	stateFailures               int
	pausedUntil                 time.Time
	resumePending               bool
	duckUntil                   time.Time
	ledOwned, ledSuspended      bool
	ledState                    string
	ledRefreshAt, ledQuietUntil time.Time
	spectrum                    *spectrumTap
	ledMu                       sync.Mutex
	output                      ledOutput
	ledPlay                     atomic.Bool
	ledSolid                    atomic.Bool
	observedNative              int
	nativeObserved              bool
	aliceIdle                   bool
	speechFreshUntil            time.Time
	volumeReady                 bool
	lastDB                      float64
	lastNative                  int
	pendingNative               int
	remotePending               bool
	remoteOldDB                 float64
	remoteDeadline              time.Time
	seen                        map[string]time.Time
	broadcast                   func(context.Context, int) error
	playbackLock                *playbackLock
	playbackPausedNative        bool
	playbackRetryAt             time.Time
	native                      nativePauser
	nativeLive                  bool
	nativeArmUntil              time.Time
	nativeNextAt                time.Time
	buttonPauseUntil            time.Time
	buttonCadence               time.Duration
	buttonSupp                  *buttonSuppression
	// buttonSession gates the Luna Alice long-poll. Without a live sender the
	// stock firmware owns the button, and polling would only burn CPU on a
	// small device while competing with the vendor stack.
	streetSession     atomic.Pointer[streetSession]
	streetLastRelease int64
	buttonSession     atomic.Bool
	rendererUpdate    func(rendererControlState)
}

// On Street a successful RGB write detaches the firmware triggers. Merely
// stopping the animator leaves a latched frame. Luna's Mango backend restores
// only an unchanged zone. Serialize Off with the animator's final write and
// retain ownership on error so the next idle tick can retry.
func (c *sharedController) releaseMango(ctx context.Context) error {
	c.ledPlay.Store(false)
	c.ledSolid.Store(false)
	c.ledMu.Lock()
	defer c.ledMu.Unlock()
	// An animation write can succeed even when a simultaneous control
	// write failed. Also check the last frame acknowledged by Luna.
	if !c.ledOwned && !c.output.held() {
		return nil
	}
	if err := c.writeLEDOff(ctx); err != nil {
		return err
	}
	c.ledOwned, c.ledState = false, ""
	return nil
}

func (c *sharedController) speech(ctx context.Context, e speechEvent, now time.Time) error {
	if e.Phase != "idle" {
		// Stop the 20 Hz writer before releasing the framebuffer. Otherwise
		// it can immediately take the ring back during a slow control tick.
		c.ledPlay.Store(false)
		c.ledSolid.Store(false)
		c.preview.gate(now, false, "Alice active")
		if c.device.Model == "mango" {
			if err := c.releaseMango(ctx); err != nil {
				aliceButtonDebug("led: Mango release failed: %v", err)
			}
		}
	}
	// Enum names come from the public Quasar AliceState schema. A lost IPC
	// observer is UNKNOWN, never fabricated IDLE. Gain also expires in receiver.
	aliceButtonDebug("speech: phase=%q final=%v initial=%v request=%v active=%v", e.Phase, e.Final, e.InitialSnapshot, e.RequestID != "", c.active)
	switch e.Phase {
	case "idle":
		c.aliceIdle = true
		c.speechFreshUntil = now.Add(3 * time.Second)
		c.ledSuspended = false
		if c.cfg.Ducking && !c.duckUntil.IsZero() {
			c.duckUntil = time.Time{}
			return c.receiver.Gain(ctx, 100, 0)
		}
		return nil // ignore retained final ASR on an IDLE snapshot.
	case "listening", "busy", "speaking", "shazam", "recognition":
		c.aliceIdle = false
		c.speechFreshUntil = now.Add(3 * time.Second)
	default:
		c.aliceIdle = false
		c.speechFreshUntil = time.Time{}
		if c.device.Model != "mango" {
			c.ledOwned = false
		}
		c.ledState = ""
		c.ledSuspended = true
		c.yieldRing(ctx)
		return nil
	}
	if !c.active {
		return nil
	}
	c.ledSuspended = true
	if c.device.Model != "mango" {
		c.ledOwned = false // Do not blank Alice's overlay on other backends.
	}
	c.ledState = ""
	c.yieldRing(ctx)
	var gainErr error
	if c.cfg.Ducking {
		c.duckUntil = now.Add(4 * time.Second)
		call, done := context.WithTimeout(ctx, receiverCallTimeout)
		gainErr = c.receiver.Gain(call, 20, 4500)
		done()
	}
	// Transport still has its own live sender and Luna checks if ducking fails.
	return errors.Join(gainErr, c.speechTransport(ctx, e, now))
}

func (c *sharedController) speechTransport(ctx context.Context, e speechEvent, now time.Time) error {
	if e.InitialSnapshot && e.RequestID != "" {
		if c.seen == nil {
			c.seen = make(map[string]time.Time)
		}
		c.seen[e.RequestID] = now
		return nil
	}
	if !c.cfg.Voice || !e.Final || e.InitialSnapshot {
		return nil
	}
	command := controlPhrase(e.Transcript)
	if command == "" {
		aliceButtonDebug("speech: route=unmatched")
		return nil
	}
	if e.RequestID == "" {
		aliceButtonDebug("speech: route=no-request command=%s", command)
		return nil
	}
	if c.seen == nil {
		c.seen = make(map[string]time.Time)
	}
	for id, at := range c.seen {
		if now.Sub(at) > 30*time.Second {
			delete(c.seen, id)
		}
	}
	if _, duplicate := c.seen[e.RequestID]; duplicate {
		return nil
	}
	if len(c.seen) >= 128 {
		return errors.New("speech deduplication capacity exceeded")
	}
	// A repeated final must not migrate to the next sender, including
	// when the first event arrived in the middle of a handover.
	c.seen[e.RequestID] = now
	// Classic may stop sending audio just before its Pause final. A
	// matching, available remote can still confirm that pause. Other
	// commands require playback or an existing resume window.
	allowPaused := now.Before(c.pausedUntil) || (command == "Pause" && c.audioActive)
	route, err := c.voiceSender(ctx, allowPaused)
	if err != nil {
		aliceButtonDebug("speech: route=%s command=%s", route, command)
		return err
	}
	// Alice can start her own player while she is still speaking the final
	// ASR. Enqueue a non-blocking pause before CANCEL_DIALOG and the sender
	// command so the stock player does not overlap AirPlay during the
	// 0.5-1 s that a Luna native-player request may take on a busy station.
	if c.cfg.NativePlayer && c.native != nil && !orionDevice(c.device) {
		if nowErr := c.native.PauseNow(); nowErr != nil {
			aliceButtonDebug("native: early pause-now failed: %v", nowErr)
		}
	}
	started := time.Now()
	if err = c.station.ClaimSpeech(ctx, e.RequestID); err != nil {
		result := "transport"
		var status claimStatusError
		switch {
		case errors.Is(err, context.DeadlineExceeded):
			result = "timeout"
		case errors.Is(err, context.Canceled):
			result = "cancelled"
		case errors.As(err, &status):
			result = fmt.Sprintf("http-%d", int(status))
		}
		aliceButtonDebug("speech: route=%s command=%s claim=failed result=%s ms=%d", route, command, result, time.Since(started).Milliseconds())
		return errors.New("speech claim failed")
	}
	if c.device.Model == "mango" {
		aliceButtonDebug("speech: claim=accepted ms=%d", time.Since(started).Milliseconds())
	}
	// CANCEL_DIALOG can take hundreds of milliseconds. A new sender may
	// have taken over, even on the same IP with a different transport.
	if current, err := c.voiceSender(ctx, allowPaused); err != nil || current != route {
		aliceButtonDebug("speech: route=%s command=%s claim=ok recheck=%s", route, command, current)
		return errors.New("sender changed or unavailable after speech claim")
	}
	if err = c.voiceCommand(ctx, command, route); err != nil {
		aliceButtonDebug("speech: route=%s command=%s claim=ok dbus=failed", route, command)
		return err
	}
	aliceButtonDebug("speech: route=%s command=%s claim=ok dbus=ok", route, command)
	c.recordTransport(command, now)
	if c.cfg.NativePlayer && c.native != nil && command != "Pause" && !orionDevice(c.device) {
		// Alice also acts on "continue"/"next" herself and can restart her own
		// player next to AirPlay. Pause it immediately (Player Pause never
		// touches the sender or her speech output) and keep a bounded handover
		// armed for a late resume after the utterance.
		// Station 3: Luna /native-player/pause paints the pause glyph about
		// once a second for 12s. ClaimSpeech already cancelled her command.
		if err = c.native.Pause(ctx); err != nil {
			aliceButtonDebug("native: immediate pause failed: %v", err)
		} else {
			aliceButtonDebug("native: immediate pause after voice transport")
			c.nativeLive = true
		}
		c.nativeArmUntil = now.Add(12 * time.Second)
		c.nativeNextAt = time.Time{}
	}
	return nil
}

// Only query live state for voice transport. Retained DACP properties alone
// do not identify a live session after a disconnect.
func (c *sharedController) voiceSender(ctx context.Context, allowPaused bool) (string, error) {
	call, done := context.WithTimeout(ctx, receiverCallTimeout)
	defer done()
	s, err := c.receiver.State(call)
	if err != nil {
		return "state-error", err
	}
	if s.Client == "" || s.Client != c.client {
		return "sender-changed", errors.New("sender changed")
	}
	if !s.Available {
		return "no-remote", errors.New("sender remote is unavailable")
	}
	if s.Connected {
		return "ap2", nil
	}
	if !s.Active && !allowPaused {
		return "inactive", errors.New("sender is no longer active")
	}
	return "dacp", nil
}

// Previous normally restarts the current song on the sender. A second press
// shortly afterwards selects the preceding item. Restart deliberately sends
// only one press; neither operation enables repeat mode.
func (c *sharedController) voiceCommand(ctx context.Context, command, route string) error {
	if command == "Restart" {
		return c.receiver.Command(ctx, "Previous")
	}
	if err := c.receiver.Command(ctx, command); err != nil {
		return err
	}
	if command != "Previous" {
		return nil
	}
	timer := time.NewTimer(350 * time.Millisecond)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
	}
	// Never deliver the second press to a new or disconnected sender.
	if current, err := c.voiceSender(ctx, time.Now().Before(c.pausedUntil)); err != nil || current != route {
		return errors.New("sender changed during previous-track command")
	}
	return c.receiver.Command(ctx, "Previous")
}

// button handles one short Alice-button press. It acts only while a sender owns
// the AirPlay session and Alice is not in a conversation, so the stock button
// keeps its meaning everywhere else. The stock short press reaches Quasar's own
// player first; a bounded native pause keeps that player from resuming next to
// AirPlay without grabbing or remapping the keypad.
func (c *sharedController) button(ctx context.Context, now time.Time) error {
	if !c.cfg.AliceButton {
		return nil
	}
	if !c.cfg.NativePlayer || c.native == nil {
		return errors.New("Alice button requires the native player handover")
	}
	s, err := c.receiver.State(ctx)
	if err != nil {
		aliceButtonDebug("button: receiver state failed: %v", err)
		return err
	}
	aliceButtonDebug("button: client=%q available=%v active=%v state=%q idle=%v fresh=%v", s.Client, s.Available, s.Active, s.PlayerState, c.aliceIdle, now.Before(c.speechFreshUntil))
	if s.Client == "" || !s.Available {
		aliceButtonDebug("button: no AirPlay session, stock behaviour")
		return nil // no AirPlay session: the firmware owns the button
	}
	if !c.aliceIdle && now.Before(c.speechFreshUntil) {
		aliceButtonDebug("button: dialogue owns the button")
		return nil // listening, speaking or a fresh dialogue owns the button
	}
	var nativeErr error
	if nativeErr = c.native.Pause(ctx); nativeErr != nil {
		aliceButtonDebug("button: native pause failed: %v", nativeErr)
		c.releaseNative()
	} else {
		c.nativeLive = true
		c.startButtonSuppression(ctx, now.Add(aliceButtonPauseHold))
	}
	playing := s.Active
	switch s.PlayerState {
	case "Playing":
		playing = true
	case "Paused", "Stopped":
		playing = false
	}
	command := "Play"
	if playing {
		command = "Pause"
	}
	cmdErr := c.receiver.Command(ctx, command)
	aliceButtonDebug("button: command=%s err=%v", command, cmdErr)
	if cmdErr == nil {
		c.recordTransport(command, now)
	}
	return errors.Join(nativeErr, cmdErr)
}

// A local pause keeps the sender available for voice resume. A new voice
// or button command supersedes any incomplete resume from the sender.
func (c *sharedController) recordTransport(command string, now time.Time) {
	c.resumePending = false
	if command == "Pause" {
		c.pausedUntil = now.Add(30 * time.Minute)
	} else {
		c.pausedUntil = time.Time{}
	}
}

// buttonSuppression is the bounded cadence that keeps Quasar's own player
// paused after a short Alice-button press. It runs off the 500 ms control loop
// so the sender toggle is not delayed and Alice's player cannot resume between
// ticks; every refresh is a non-blocking write.
type buttonSuppression struct {
	stop chan struct{}
	done chan struct{}
}

func (c *sharedController) startButtonSuppression(ctx context.Context, until time.Time) {
	c.stopButtonSuppression()
	c.buttonPauseUntil = until
	s := &buttonSuppression{stop: make(chan struct{}), done: make(chan struct{})}
	c.buttonSupp = s
	cadence := c.buttonCadence
	if cadence <= 0 {
		cadence = aliceButtonPauseEvery
	}
	aliceButtonDebug("suppression: start cadence=%s hold=%s", cadence, time.Until(until).Round(time.Millisecond))
	// The caller's context belongs to one control-loop event and is cancelled
	// as soon as the press handler returns. The cadence is bounded by its own
	// window and by stopButtonSuppression, so it must not inherit that deadline.
	ctx = context.WithoutCancel(ctx)
	go func() {
		defer close(s.done)
		defer aliceButtonDebug("suppression: ended")
		ticker := time.NewTicker(cadence)
		defer ticker.Stop()
		timer := time.NewTimer(time.Until(until))
		defer timer.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-s.stop:
				return
			case <-timer.C:
				return
			case <-ticker.C:
				if err := c.native.PauseNow(); err != nil {
					aliceButtonDebug("suppression: pause failed: %v", err)
					return
				}
			}
		}
	}()
}

// stopButtonSuppression ends the cadence and waits briefly for its goroutine.
// PauseNow is a non-blocking write, so the wait is effectively immediate.
func (c *sharedController) stopButtonSuppression() {
	s := c.buttonSupp
	c.buttonSupp = nil
	c.buttonPauseUntil = time.Time{}
	if s == nil {
		return
	}
	close(s.stop)
	select {
	case <-s.done:
	case <-time.After(time.Second):
	}
}

func (c *sharedController) tick(ctx context.Context, now time.Time) (retErr error) {
	// Do not close the animation gates up front: this tick may spend 250-400 ms
	// in native volume and receiver calls, and clearing the gates here froze
	// the spectrum for most of every tick. Each branch below sets the final
	// gates once the session state is known.
	started := time.Now()
	// Ducking is a stream-gain lease, not station state. Renew or release it
	// before State so an unresponsive property read cannot outlive the lease.
	duckErr := c.refreshDucking(ctx, now)
	defer func() { retErr = errors.Join(retErr, duckErr) }()
	var stateErr error
	defer func() { retErr = errors.Join(retErr, stateErr) }()
	s, err := c.receiver.State(ctx)
	if elapsed := time.Since(started); elapsed > 250*time.Millisecond {
		fmt.Fprintf(os.Stderr, "volume timing: receiver state=%s success=%t\n", elapsed.Round(time.Millisecond), err == nil)
	}
	stale := false
	if err != nil {
		c.streetDetach()
		c.stateFailures++
		switch {
		case c.haveState && now.Sub(c.lastStateAt) <= receiverStateCacheLimit:
			// One lost reply is not a disconnected sender. Reuse the last
			// good state for indication and ducking, but never write volume
			// or transport commands from it.
			s = c.lastState
			stale = true
			// Keep driving indication and ducking from the cached state, but
			// still report repeated failures so the control loop backs off
			// instead of polling a wedged receiver every tick.
			if c.stateFailures >= 3 {
				stateErr = err
			}
			aliceButtonDebug("state: cached receiver state age=%s: %v", now.Sub(c.lastStateAt).Round(time.Millisecond), err)
		case c.stateFailures < 3:
			// Keep the previous session flags until the failure repeats.
			c.ledPlay.Store(false)
			c.ledSolid.Store(false)
			return err
		default:
			return errors.Join(err, c.receiverLost(ctx, now))
		}
	} else {
		c.stateFailures = 0
	}
	if !stale {
		c.streetAttach(s, now)
	}
	c.buttonSession.Store(s.Client != "" && s.Available)
	if !validDB(s.DB) {
		c.ledPlay.Store(false)
		c.ledSolid.Store(false)
		return errors.New("invalid AirPlay volume")
	}
	if !stale {
		// Active and PlayerState come from separate D-Bus reads. Remember
		// the transition to Playing until Active catches up. A repeated
		// pre-pause Playing reply alone must not cancel a local pause.
		if !now.Before(c.pausedUntil) || s.PlayerState != "Playing" {
			c.resumePending = false
		} else if c.lastState.PlayerState != "Playing" {
			c.resumePending = true
		}
		if c.resumePending && s.Active {
			c.pausedUntil, c.resumePending = time.Time{}, false
		}
		c.lastState = s
		c.lastStateAt = now
		c.haveState = true
	}
	if s.Client != c.client {
		if c.client != "" && s.Client != "" {
			c.playbackPausedNative = false
			c.playbackRetryAt = time.Time{}
		}
		// A changed sender must never receive a stale resume or volume request.
		c.client = s.Client
		c.pausedUntil, c.resumePending = time.Time{}, false
		c.volumeReady = false
		c.remotePending = false
		c.nativeObserved = false
		c.ledSuspended = false
		c.ledState = ""
		// The button handover is sender-independent and already validated by the
		// press; keep it until its own bounded window ends.
		c.nativeArmUntil = time.Time{}
		c.nativeNextAt = time.Time{}
		if c.buttonSupp == nil {
			c.releaseNative()
		}
	}
	var playbackErr error
	if !stale {
		playbackErr = c.playbackHandoff(ctx, s, now)
		if !s.Available || s.Client == "" {
			// The sender's control channel is gone: a remembered pause must not keep
			// the indication lit after AirPlay has left.
			c.pausedUntil, c.resumePending = time.Time{}, false
		}
	}
	wasActive := c.active
	c.audioActive = s.Active
	// An attached AirPlay 2 output owns the session before RECORD/audio starts.
	// Available alone is not enough: classic DACP metadata may be retained after
	// a sender disconnects. Connected comes from the live paired event channel.
	c.active = s.Active || s.Connected && s.Client != "" || s.Available && s.Client != "" && now.Before(c.pausedUntil)
	// The button suppression runs on its own bounded cadence. The control loop
	// only releases it when the window has elapsed in loop time, so a sender
	// that reports Paused still keeps the native player suppressed.
	if c.buttonSupp != nil && !now.Before(c.buttonPauseUntil) {
		if c.nativeArmUntil.IsZero() {
			c.releaseNative()
		} else {
			c.stopButtonSuppression()
		}
	}
	if !c.active {
		c.ledPlay.Store(false)
		c.ledSolid.Store(false)
		c.volumeReady = false
		c.remotePending = false
		c.ledSuspended = false
		if c.buttonSupp == nil {
			c.releaseNative()
		}
		if c.cfg.Ducking && !c.duckUntil.IsZero() {
			c.duckUntil = time.Time{}
			if err = c.receiver.Gain(ctx, 100, 0); err != nil {
				return err
			}
		}
		if c.preview.active(now) {
			reason := ""
			if !c.aliceIdle {
				reason = "Alice active"
			} else if now.Before(c.ledQuietUntil) {
				reason = "volume overlay"
			}
			volumeOK := true
			if c.cfg.NativeVolume {
				value, volumeErr := c.station.GetVolume(ctx)
				if volumeErr != nil {
					volumeOK, reason = false, "native volume unavailable"
				} else {
					c.preview.observeVolume(value, now)
				}
			}
			c.preview.gate(now, volumeOK && c.cfg.LEDs && c.aliceIdle && !now.Before(c.ledQuietUntil), reason)
			return nil
		}
		if c.device.Model == "mango" {
			return c.releaseMango(ctx)
		}
		c.releaseRing(ctx)
		if c.ledOwned {
			c.ledOwned = false
			c.ledState = ""
			return c.writeLEDOff(ctx)
		}
		return nil
	}
	if !wasActive {
		c.volumeReady = false
	}
	var nativeErr error
	if c.cfg.NativePlayer && c.native != nil && !c.nativeArmUntil.IsZero() {
		switch {
		case !now.Before(c.nativeArmUntil):
			aliceButtonDebug("native: voice handover window expired")
			c.nativeArmUntil = time.Time{}
			c.nativeNextAt = time.Time{}
			if c.buttonSupp == nil {
				c.releaseNative()
			}
		// The bounded window is the freshness proof. Alice's own player can
		// start several seconds after the utterance, so a stale speech event
		// must not hide it: aliceIdle already excludes listening/speaking.
		case !stale && c.aliceIdle && !now.Before(c.nativeNextAt):
			c.nativeNextAt = now.Add(time.Second)
			if nativeErr = c.native.Pause(ctx); nativeErr != nil {
				aliceButtonDebug("native: voice handover pause failed: %v", nativeErr)
				c.releaseNative()
			} else {
				aliceButtonDebug("native: voice handover paused native player")
				c.nativeLive = true
			}
		}
	}
	var volumeErr error
	if c.cfg.NativeVolume && !stale {
		volumeErr = c.syncVolume(ctx, s, now)
	}
	if c.preview.active(now) {
		reason := ""
		if !c.aliceIdle {
			reason = "Alice active"
		} else if now.Before(c.ledQuietUntil) {
			reason = "volume overlay"
		}
		c.preview.gate(now, c.cfg.LEDs && c.aliceIdle && !c.ledSuspended && !now.Before(c.ledQuietUntil), reason)
		return errors.Join(playbackErr, nativeErr, volumeErr)
	}
	// Sender feedback must not gate unrelated indication. Repaint slowly after
	// native volume has settled: its overlay can replace our one-shot frame.
	// An observed legacy renderer remains the sole UI owner. Keep LEDs in
	// the config so indication-only setups still subscribe to Alice's state.
	ind, indication := c.station.(indicationStation)
	_, leased := c.station.(ringReleaser)
	// A framebuffer backend owns the vendor LED thread for the whole session:
	// do not wait for a fresh idle snapshot, because the sender may attach
	// before Alice emits another idle event. A normal session repaints too,
	// otherwise the first frame painted before the artwork arrived stays until
	// Alice speaks again.
	fresh := now.Before(c.speechFreshUntil) || c.active || leased
	ledAllowed := c.cfg.LEDs && c.rendererUpdate == nil && c.ledCount > 0 && c.aliceIdle && fresh && !c.ledSuspended && !now.Before(c.ledQuietUntil)
	if !ledAllowed {
		if c.device.Model == "mango" {
			return errors.Join(playbackErr, nativeErr, volumeErr, c.releaseMango(ctx))
		}
		c.ledPlay.Store(false)
		c.ledSolid.Store(false)
	}
	if leased && !ledAllowed {
		c.releaseRing(ctx)
		c.ledOwned, c.ledState = false, ""
	}
	if ledAllowed {
		useSpectrum := c.cfg.useSpectrum()
		coverOnly := indication && !useSpectrum
		// In cover-only mode there is no PCM tap to confirm a pause while
		// the receiver still reports Active.
		senderPaused := s.PlayerState == "Paused" || s.PlayerState == "Stopped"
		state := "playing"
		if !s.Active || now.Before(c.pausedUntil) || (coverOnly && senderPaused) {
			state = "paused"
		}
		level := currentLEDLevel(c.spectrum, c.cfg.LEDLevel)
		if level == 0 {
			if indication {
				level = 200
			} else {
				level = 16 // retain the original opt-in default
			}
		}
		// Give the animator sole ownership once its input is ready. A
		// framebuffer in cover-only mode follows artwork without PCM; in
		// spectrum modes it must stay dim until the first audio frame.
		if state == "playing" && c.spectrum != nil &&
			((useSpectrum && c.spectrum.playing(now)) || (coverOnly && c.spectrum.hasArtwork())) {
			c.ledPlay.Store(useSpectrum)
			c.ledSolid.Store(coverOnly)
			c.ledOwned = true
			c.ledState = "playing"
			c.ledRefreshAt = now.Add(100 * time.Millisecond)
			return errors.Join(playbackErr, nativeErr, volumeErr)
		}
		// Only non-framebuffer rings use artwork as a fallback.
		c.ledPlay.Store(false)
		c.ledSolid.Store(!indication && c.spectrum != nil)
		if indication {
			if !c.ledOwned || c.ledState != state || !now.Before(c.ledRefreshAt) {
				// Drain any frame already past the animator's final gate check
				// before painting the steady frame for pause or initial attach.
				c.ledMu.Lock()
				err = ind.Indicate(ctx, state, level)
				c.ledMu.Unlock()
				if err != nil {
					if errors.Is(err, errFramebufferBusy) {
						// The vendor LED thread could not be leased. Do not
						// fight it with a write or paint over its animation.
						c.ledOwned, c.ledState = false, ""
						return errors.Join(playbackErr, nativeErr, volumeErr)
					}
					aliceButtonDebug("led: indicate failed: %v", err)
					return errors.Join(playbackErr, nativeErr, volumeErr, err)
				}
				aliceButtonDebug("led: framebuffer state=%s level=%d", state, level)
				c.ledOwned, c.ledState = true, state
				c.ledRefreshAt = now.Add(3 * time.Second)
			}
		} else if !c.ledOwned || !now.Before(c.ledRefreshAt) {
			colors := make([]string, c.ledCount)
			for i := range colors {
				colors[i] = fmt.Sprintf("#00%02x%02x", level, level/2)
			}
			// Solid indication follows the cover too; the teal frame above is
			// only the fallback while the artwork is unknown.
			if c.spectrum != nil {
				if art := c.spectrum.solidFrame(c.ledCount, level); art != nil {
					colors = art
				}
			}
			c.ledMu.Lock()
			err = c.writeLEDColors(ctx, colors)
			c.ledMu.Unlock()
			if err != nil {
				aliceButtonDebug("led: colors failed: %v", err)
				return errors.Join(playbackErr, nativeErr, volumeErr, err)
			}
			aliceButtonDebug("led: ring state=%s level=%d", state, level)
			c.ledOwned = true
			// A solid artwork frame is cheap; repaint often so a new cover and
			// its palette appear without a multi-second lag.
			c.ledRefreshAt = now.Add(500 * time.Millisecond)
		}
	}
	return errors.Join(playbackErr, nativeErr, volumeErr)
}

// A cached playing session can own both a kernel lock and a framebuffer
// lease. Dropping the bookkeeping alone would leave the LED animator paused.
func (c *sharedController) receiverLost(ctx context.Context, now time.Time) error {
	c.playbackLock.release()
	c.preview.gate(now, false, "receiver unavailable")
	c.streetDetach()
	c.buttonSession.Store(false)
	c.haveState, c.active, c.audioActive = false, false, false
	c.client, c.lastState = "", receiverState{}
	c.volumeReady, c.remotePending, c.nativeObserved = false, false, false
	c.pendingNative = -1
	c.pausedUntil, c.resumePending = time.Time{}, false
	c.playbackPausedNative, c.playbackRetryAt = false, time.Time{}
	c.releaseNative()
	c.duckUntil = time.Time{} // the receiver expires the last gain lease itself
	c.ledPlay.Store(false)
	c.ledSolid.Store(false)
	c.ledSuspended = true
	if c.device.Model == "mango" {
		return c.releaseMango(ctx)
	}
	c.ledMu.Lock()
	defer c.ledMu.Unlock()
	if _, leased := c.station.(ringReleaser); leased {
		c.releaseRing(ctx)
	} else if c.ledOwned && c.aliceIdle {
		_ = c.writeLEDOff(ctx)
	}
	c.ledOwned, c.ledState = false, ""
	return nil
}

// refreshDucking renews or releases the stream-gain lease with its own short
// budget. It runs before State so ducking does not depend on a property read
// that may never answer.
func (c *sharedController) refreshDucking(ctx context.Context, now time.Time) error {
	if !c.cfg.Ducking || c.duckUntil.IsZero() {
		return nil
	}
	call, done := context.WithTimeout(ctx, receiverCallTimeout)
	defer done()
	if !now.Before(c.duckUntil) {
		c.duckUntil = time.Time{}
		return c.receiver.Gain(call, 100, 0)
	}
	if now.Before(c.speechFreshUntil) {
		return c.receiver.Gain(call, 20, 4500)
	}
	return nil
}

// releaseNative ends a handover and terminates the SDK session; it is called
// on expiry, sender change, inactivity and shutdown so no CLI process remains.
func (c *sharedController) releaseNative() {
	c.nativeArmUntil = time.Time{}
	c.nativeNextAt = time.Time{}
	c.stopButtonSuppression()
	if c.native != nil && c.nativeLive {
		c.nativeLive = false
		c.native.Stop()
	}
}

func (c *sharedController) syncVolume(ctx context.Context, s receiverState, now time.Time) error {
	// A known new sender level wins after initial handoff. SetVolume still
	// performs the backend's guarded write and readback; avoid only the
	// redundant native read before that operation in the same tick budget.
	if c.volumeReady && (s.Available || s.Classic) && s.Client != "" && validDB(s.DB) &&
		math.Abs(s.DB-c.lastDB) > 0.01 &&
		(!c.remotePending || math.Abs(s.DB-c.remoteOldDB) > 0.01) {
		// A genuinely new phone adjustment supersedes an outstanding handoff.
		// Do not put a potentially slow native GET ahead of its guarded write.
		// Retained pre-handoff metadata still waits for acknowledgement below.
		c.remotePending = false
		return c.applySenderVolume(ctx, s, now)
	}
	started := time.Now()
	v, err := c.station.GetVolume(ctx)
	if elapsed := time.Since(started); elapsed > 250*time.Millisecond {
		fmt.Fprintf(os.Stderr, "volume timing: native read=%s success=%t\n", elapsed.Round(time.Millisecond), err == nil)
	}
	if err != nil {
		c.volumeReady = false
		c.ledQuietUntil = now.Add(2 * time.Second)
		return err
	}
	native, err := nativePercent(v)
	if err != nil {
		c.volumeReady = false
		return err
	}
	if c.nativeObserved && native != c.observedNative {
		c.ledQuietUntil = now.Add(2 * time.Second)
	}
	c.nativeObserved = true
	c.observedNative = native
	if c.remotePending {
		if math.Abs(s.DB-c.lastDB) <= 0.01 {
			c.remotePending = false
		} else if math.Abs(s.DB-c.remoteOldDB) <= 0.01 && now.Before(c.remoteDeadline) {
			return nil
		} else if !now.Before(c.remoteDeadline) {
			c.remotePending = false
			c.volumeReady = false
			fmt.Fprintf(os.Stderr, "volume: sender ack timed out (db=%.2f last=%.2f native=%d)\n", s.DB, c.lastDB, native)
			return errors.New("sender volume acknowledgement timed out")
		} else {
			c.remotePending = false
		} // A genuinely new phone-side change wins.
	}
	if !c.volumeReady {
		// Start at the station's current native level, never at a remembered
		// handset level. Publish it to the sender without writing native volume.
		// Until its control channel is ready, keep native unchanged and retry.
		if s.Client == "" || (!s.Available && !s.Classic) {
			return nil
		}
		if !s.Available {
			// Classic AirPlay (AirPlay 1) has no DACP availability flag, but its
			// RTSP volume updates still reach AirplayVolume. Remember the first
			// reported level as the baseline instead of applying it immediately:
			// a phone with a high saved slider must not jump a quiet station on
			// attach. Later sender changes still drive the station.
			c.lastDB = s.DB
			c.lastNative = native
			c.pendingNative = -1
			c.volumeReady = true
			return nil
		}
		target := percentDB(native)
		if math.Abs(s.DB-target) > 0.01 {
			fmt.Fprintf(os.Stderr, "volume: initial publish native=%d%% -> sender db=%.2f\n", native, target)
			if err = c.receiver.Volume(ctx, target); err != nil {
				return err
			}
			// Metadata may still contain the old sender value for several ticks.
			// Do not echo that value into native volume while awaiting the ack.
			c.remotePending = true
			c.remoteOldDB = s.DB
			c.remoteDeadline = now.Add(3 * time.Second)
		}
		c.lastDB = target
		c.lastNative = native
		c.pendingNative = -1
		c.volumeReady = true
	} else if math.Abs(s.DB-c.lastDB) > 0.01 {
		// A status timeout can leave only retained D-Bus metadata.
		if s.Client == "" || (!s.Classic && !s.Available) {
			return nil
		}
		return c.applySenderVolume(ctx, s, now)
	} else if native != c.lastNative && !now.Before(c.duckUntil) {
		// Two stable observations suppress native transition/quantisation noise.
		if c.pendingNative == native {
			if !s.Available {
				// Classic AirPlay has no remote volume notification; remember
				// the station level so the pending branch does not spin.
				c.lastNative = native
				c.pendingNative = -1
				return nil
			}
			fmt.Fprintf(os.Stderr, "volume: station native=%d%% -> sender db=%.2f\n", native, percentDB(native))
			if err = c.receiver.Volume(ctx, percentDB(native)); err != nil {
				return err
			}
			c.remotePending = true
			c.remoteOldDB = s.DB
			c.remoteDeadline = now.Add(3 * time.Second)
			c.lastNative = native
			c.lastDB = percentDB(native)
			c.pendingNative = -1
			if c.broadcast != nil {
				if err = c.broadcast(ctx, native); err != nil {
					return err
				}
			}
		} else {
			c.pendingNative = native
		}
	} else {
		c.pendingNative = -1
	}
	return nil
}

func (c *sharedController) applySenderVolume(ctx context.Context, s receiverState, now time.Time) error {
	target := dbPercentStep(s.DB, c.volumeStep)
	fmt.Fprintf(os.Stderr, "volume: sender db=%.2f -> %d%% (last db=%.2f native=%d)\n", s.DB, target, c.lastDB, c.lastNative)
	started := time.Now()
	actual, err := c.station.SetVolume(ctx, target)
	fmt.Fprintf(os.Stderr, "volume timing: write+readback=%s success=%t\n", time.Since(started).Round(time.Millisecond), err == nil)
	if err != nil {
		c.volumeReady = false
		return err
	}
	native, err := nativePercent(actual)
	if err != nil {
		c.volumeReady = false
		return err
	}
	// SetVolume returned a confirmed readback. Publish it to the renderer
	// now instead of showing the previous level until the next poll.
	c.nativeObserved = true
	c.observedNative = native
	c.lastNative = native
	c.lastDB = s.DB
	c.pendingNative = -1
	c.ledQuietUntil = now.Add(2 * time.Second)
	fmt.Fprintf(os.Stderr, "volume: applied readback=%d%% for sender db=%.2f\n", native, s.DB)
	return nil
}

// Stop must not restore Master, restart Alice, touch clocks, or paint over Alice.
func (c *sharedController) close(ctx context.Context) {
	c.ledPlay.Store(false)
	c.ledSolid.Store(false)
	if c.preview != nil {
		c.preview.gate(time.Now(), false, "service stopped")
		c.preview.mu.Lock()
		if c.preview.drawn && c.aliceIdle {
			c.ledOwned = true
		}
		c.preview.id, c.preview.colors, c.preview.drawn = "", nil, false
		c.preview.mu.Unlock()
	}
	if c.cfg.Ducking {
		_ = c.receiver.Gain(ctx, 100, 0)
	}
	if c.device.Model == "mango" {
		_ = c.releaseMango(ctx)
	} else if c.ledOwned {
		_ = c.writeLEDOff(ctx)
		c.ledOwned = false
		c.ledState = ""
	}
	c.releaseRing(ctx)
	c.releaseNative()
}

// The animator checks its gates again under ledMu. Wait for any last
// in-flight write before letting the firmware paint its speech overlay.
func (c *sharedController) yieldRing(ctx context.Context) {
	c.ledMu.Lock()
	defer c.ledMu.Unlock()
	if r, ok := c.station.(interface{ ReleaseForSpeech() error }); ok {
		err := r.ReleaseForSpeech()
		c.output.record(nil, [4]float64{}, true, err, time.Now())
		if err != nil {
			aliceButtonDebug("led: speech release failed: %v", err)
		}
		return
	}
	c.releaseRing(ctx)
}

// releaseRing hands a leased framebuffer ring back to the station. It is a
// no-op for sysfs stations, whose Off already means "stop painting".
func (c *sharedController) releaseRing(ctx context.Context) {
	if r, ok := c.station.(ringReleaser); ok {
		err := r.Release(ctx)
		c.output.record(nil, [4]float64{}, true, err, time.Now())
		if err != nil {
			aliceButtonDebug("led: ring release failed: %v", err)
		}
	}
}

func supportedLEDCount(d yamDevice) int {
	// Only documented YAM capabilities, never a guessed Station2 framebuffer.
	// A station exposes either an RGB ring (led.ring.rgb/led.ring.N) or an RGB
	// logo light (led.logo.rgb/led.logo.N); both answer the same /led API.
	prefix := ""
	switch {
	case feature(d, "led.ring.rgb"):
		prefix = "led.ring."
	case feature(d, "led.logo.rgb"):
		prefix = "led.logo."
	default:
		return 0
	}
	// The zone count is advertised per model (3, 4, 6, 12, 24, 36...). Read the
	// number instead of keeping a list that silently disables new stations.
	count := 0
	for _, f := range d.Features {
		value, ok := strings.CutPrefix(f, prefix)
		if !ok || value == "rgb" {
			continue
		}
		n, err := strconv.Atoi(value)
		if err == nil && n > count {
			count = n
		}
	}
	return count
}

// spectrumSupported keeps artwork and the PCM spectrum off the big-screen
// stations. Every other model uses the capability check, so a station without
// an RGB ring stays on its existing indication.
func spectrumSupported(d yamDevice) bool {
	switch d.Model {
	case "yandexstation_3", "orion":
		return false
	case "yandexstation_2":
		// Station 2 has a real 89-pixel framebuffer ring with a dedicated
		// takeover backend. Do not require the generic capability list here;
		// older YAM builds omitted it while the ring was always present.
		return true
	}
	return supportedLEDCount(d) > 0
}
