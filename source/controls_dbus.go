package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/godbus/dbus/v5"
)

const receiverBusName = "org.gnome.ShairportSync"
const remoteInterface = receiverBusName + ".RemoteControl"

// A control tick has a 4 s budget shared by several D-Bus calls. Keep each
// call shorter than that, and keep the last good receiver state briefly so
// one lost reply does not look like a disconnected sender.
const (
	receiverCallTimeout     = 700 * time.Millisecond
	receiverStateCacheLimit = 5 * time.Second
)

type dbusReceiver struct {
	conn           *dbus.Conn
	statusFailures int
	statusRetryAt  time.Time
}

func openReceiver(bus string) (*dbusReceiver, error) {
	c, err := dbus.Connect("unix:path=" + bus)
	if err != nil {
		return nil, err
	}
	return &dbusReceiver{conn: c}, nil
}
func (r *dbusReceiver) State(ctx context.Context) (receiverState, error) {
	o := r.conn.Object(receiverBusName, "/org/gnome/ShairportSync")
	get := func(iface string) (map[string]dbus.Variant, error) {
		call, done := context.WithTimeout(ctx, receiverCallTimeout)
		defer done()
		var props map[string]dbus.Variant
		err := o.CallWithContext(call, "org.freedesktop.DBus.Properties.GetAll", 0, iface).Store(&props)
		return props, err
	}
	a, err := get(receiverBusName)
	if err != nil {
		return receiverState{}, err
	}
	b, err := get(remoteInterface)
	if err != nil {
		return receiverState{}, err
	}
	s := receiverState{}
	var ok bool
	if s.Active, ok = a["Active"].Value().(bool); !ok {
		return s, errors.New("missing receiver Active")
	}
	if s.Available, ok = b["Available"].Value().(bool); !ok {
		return s, errors.New("missing receiver remote Available")
	}
	if s.Client, ok = b["Client"].Value().(string); !ok {
		return s, errors.New("missing receiver Client")
	}
	if s.DB, ok = b["AirplayVolume"].Value().(float64); !ok {
		return s, errors.New("missing receiver AirplayVolume")
	}
	// PlayerState distinguishes a sender pause from an idle receiver. Older
	// builds may omit it; Active remains the fallback.
	if v, ok := b["PlayerState"].Value().(string); ok {
		s.PlayerState = v
	}
	// Always ask, even when classic DACP is available. Its retained Client and
	// Active metadata may lag the initial AirPlay 2 attachment until audio starts.
	// This method reports the principal live event connection and its own client,
	// so it is authoritative over stale/empty classic metadata.
	var version uint32
	var modern bool
	var client string
	// Best effort: an optional status method must not discard properties
	// that were already read. Classic metadata remains the fallback.
	// A wedged status handler blocks shairport's main loop for everyone, so
	// after a timeout stop asking for a while instead of every tick.
	if time.Now().After(r.statusRetryAt) {
		call, done := context.WithTimeout(ctx, receiverCallTimeout)
		statusErr := o.CallWithContext(call, receiverBusName+".GetControlStatus", 0).Store(&version, &modern, &client)
		done()
		if statusErr != nil {
			var remote dbus.Error
			if errors.As(statusErr, &remote) && remote.Name == receiverBusName+".Busy" {
				return receiverState{}, statusErr
			}
			if ctx.Err() != nil {
				return receiverState{}, ctx.Err()
			}
			version, modern, client = 0, false, ""
			r.statusFailures++
			r.statusRetryAt = time.Now().Add(receiverCallTimeout * time.Duration(1<<min(r.statusFailures, 6)))
		} else {
			r.statusFailures = 0
			r.statusRetryAt = time.Time{}
		}
	}
	return withControlStatus(s, version, modern, client), nil
}

func withControlStatus(s receiverState, version uint32, modern bool, client string) receiverState {
	if version != 1 || client == "" {
		return s
	}
	if modern {
		s.Connected, s.Available = true, true
	} else {
		// The DACP property may still refer to the previous sender.
		s.Classic = true
		s.Available = s.Available && s.Client == client
	}
	s.Client = client
	return s
}

func (r *dbusReceiver) Command(ctx context.Context, command string) error {
	switch command {
	case "Pause", "Play", "Next", "Previous", "PlayPause":
	default:
		return errors.New("unsupported remote method")
	}
	call, done := context.WithTimeout(ctx, receiverCallTimeout)
	defer done()
	return r.conn.Object(receiverBusName, "/org/gnome/ShairportSync").CallWithContext(call, remoteInterface+"."+command, 0).Err
}
func (r *dbusReceiver) Volume(ctx context.Context, v float64) error {
	if !validDB(v) {
		return errors.New("invalid remote volume")
	}
	return r.conn.Object(receiverBusName, "/org/gnome/ShairportSync").CallWithContext(ctx, remoteInterface+".SetAirplayVolume", 0, v).Err
}
func (r *dbusReceiver) Gain(ctx context.Context, percent, lease uint32) error {
	if percent > 100 || lease > 5000 {
		return errors.New("invalid stream gain lease")
	}
	return r.conn.Object(receiverBusName, "/org/gnome/ShairportSync").CallWithContext(ctx, receiverBusName+".SetStreamGain", 0, percent, lease).Err
}

type yamControlStation struct {
	model  string
	api    *yamAPI
	volume volumeControl
}

func (s yamControlStation) GetVolume(ctx context.Context) (float64, error) {
	if s.volume == nil {
		return 0, errors.New("volume dependency not enabled")
	}
	return s.volume.GetVolume(ctx)
}
func (s yamControlStation) SetVolume(ctx context.Context, v int) (float64, error) {
	if s.volume == nil {
		return 0, errors.New("volume dependency not enabled")
	}
	return s.volume.SetVolume(ctx, v)
}
func (s yamControlStation) Colors(ctx context.Context, v []string) error {
	return s.api.requestContext(ctx, "POST", "/led", map[string]any{"colors": v}, nil)
}
func (s yamControlStation) Off(ctx context.Context) error {
	return s.api.requestContext(ctx, "POST", "/led/off", map[string]any{}, nil)
}
func (s yamControlStation) ClaimSpeech(ctx context.Context, id string) error {
	api := *s.api
	if s.model == "mango" && api.slowClient != nil {
		// Luna validates the one-shot claim before waiting on Quasar.
		// Allow time for the response, within the original control deadline.
		// Never replay the claim or send a command without confirmation.
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 2400*time.Millisecond)
		defer cancel()
		api.client = api.slowClient
	}
	return api.requestContext(ctx, "POST", "/command/cancel", map[string]any{"request_id": id}, nil)
}

func serveControls(ctx context.Context, bus string, api *yamAPI, d yamDevice, cfg controlsConfig) error {
	return serveControlsObserved(ctx, bus, api, d, cfg, nil)
}

func serveControlsObserved(ctx context.Context, bus string, api *yamAPI, d yamDevice, cfg controlsConfig, observer func(rendererControlState)) error {
	return serveControlsUI(ctx, bus, api, d, cfg, observer, nil, false)
}

// serveControlsUI also attaches the optional spectrum tap. animateRing is true
// when the controls tick owns the RGB ring; clock renderers feed the tap from
// their own display loop instead.
// configureSolidFloor sets how far a dim artwork is lifted on a solid frame.
// It runs from configureSpectrum, which every tap goes through: models that
// keep the PCM animation off still paint a solid cover.
func configureSolidFloor(d yamDevice, tap *spectrumTap) {
	if tap == nil {
		return
	}
	floor := solidMinValue
	if d.Model == "yandexmini" || d.Model == "YandexStationMini" {
		// The six-zone logo runs at the LED driver's stock current and reads
		// as underdriven at the tuned floor, so it uses the whole range.
		floor = solidFullValue
	}
	tap.mu.Lock()
	tap.solidFloor = floor
	tap.mu.Unlock()
	fmt.Fprintf(os.Stderr, "airplay spectrum: solid frame floor %.2f\n", floor)
}

// serveControlsUI also attaches the optional spectrum tap. animateRing is true
// when the controls tick owns the RGB ring; clock renderers feed the tap from
// their own display loop instead.
func serveControlsUI(ctx context.Context, bus string, api *yamAPI, d yamDevice, cfg controlsConfig, observer func(rendererControlState), spectrum *spectrumTap, animateRing bool) error {
	r, err := openReceiver(bus)
	if err != nil {
		return err
	}
	defer r.conn.Close()
	volume, err := controlsVolume(ctx, api, d, cfg)
	if err != nil {
		return err
	}
	station := controlStation(yamControlStation{api: api, volume: volume, model: d.Model})
	ledCount := supportedLEDCount(d)
	if orionDevice(d) {
		cfg.LEDs = false
		ledCount = 0
		off, done := context.WithTimeout(ctx, 2*time.Second)
		_ = station.Off(off)
		done()
	}
	if cfg.LEDs && d.Model == "yandexstation_2" {
		// Station 2 exposes an 89x1 framebuffer instead of a sysfs ring and YAM
		// has no framebuffer LED backend. Paint the ring here; a geometry
		// mismatch leaves indication off rather than writing an unknown frame.
		if fb, e := openStation2LED(); e == nil {
			station = framebufferStation{yamControlStation: yamControlStation{api: api, volume: volume}, fb: fb}
			ledCount = station2LEDs
			// The next-version panel uses the same expiring preview broker on
			// every model. Do not start the legacy file watcher as a second owner.
			defer func() {
				stop, done := context.WithTimeout(context.Background(), time.Second)
				defer done()
				_ = fb.Off(stop)
				_ = fb.Close()
			}()
		} else {
			fmt.Fprintf(os.Stderr, "station-airplay: Station 2 indication unavailable: %v\n", e)
		}
	}
	c := &sharedController{cfg: cfg, receiver: r, station: station, ledCount: ledCount, rendererUpdate: observer, spectrum: spectrum}
	c.playbackLock = &playbackLock{path: "/run/station-airplay/playback.lock", externalDisplay: d.Model == "yandexstation_2" && !cfg.LEDs}
	defer c.playbackLock.release()
	c.device = d
	if d.Model == "mango" {
		// Native observations are on a five-percent grid. Match that grid
		// on phone writes as well, including the zero/mute endpoint.
		c.volumeStep = 5
	}
	c.preview = &ledPreview{}
	previewCtx, stopPreview := context.WithCancel(ctx)
	previewDone := make(chan struct{})
	go func() { defer close(previewDone); runPreview(previewCtx, c) }()
	defer func() { stopPreview(); <-previewDone }()
	stopPanel, panelErr := startControlPanel(ctx, c, cfg.configPath, panelSocket)
	if panelErr != nil {
		fmt.Fprintf(os.Stderr, "station-airplay: control panel unavailable: %v\n", panelErr)
	} else {
		defer stopPanel()
	}
	if spectrum != nil && animateRing && cfg.LEDs && ledCount > 0 {
		if err = configureSpectrum(d, cfg, spectrum); err != nil {
			return err
		}
		go runSpectrumLEDs(ctx, c, spectrum, spectrumLEDLevel(cfg))
	}
	if cfg.NativePlayer {
		if _, err := lunaServerRoot(api.base); err == nil {
			native := newLunaNativePlayer(api)
			c.native = native
			defer native.Close()
		} else {
			c.native = newNativePlayer(quasarCLIPath)
		}
	}
	buttonEvents := make(chan struct{}, 1)
	if cfg.AliceButton {
		if _, err := lunaServerRoot(api.base); err == nil {
			go watchLunaAliceButton(ctx, api, &c.buttonSession, buttonEvents)
		} else {
			event, e := findAliceButtonEvent("/dev/input")
			if e != nil {
				return e
			}
			go watchAliceButton(ctx, filepath.Join("/dev/input", event), buttonEvents)
		}
	}
	groupEvents := make(chan groupMessage, 8)
	if cfg.Group != nil {
		if !cfg.NativeVolume {
			return errors.New("group volume requires native_volume")
		}
		p, ok := profileForDevice(d, true)
		if !ok {
			return errors.New("unknown group profile")
		}
		p, err = profileWithRoom(p, d.Room)
		if err != nil {
			return err
		}
		bridge, e := openGroup(*cfg.Group, p.name, r)
		if e != nil {
			return e
		}
		defer bridge.conn.Close()
		c.broadcast = bridge.broadcast
		done := make(chan struct{})
		go func() { defer close(done); bridge.listen(ctx, groupEvents) }()
		defer func() { <-done }()
		return runControlLoop(ctx, c, api, cfg, groupEvents, buttonEvents, bridge)
	}
	return runControlLoop(ctx, c, api, cfg, groupEvents, buttonEvents, nil)
}

// Luna's speech reader waits up to 800 ms in IOHub. With a busy
// two-core Street the local HTTP round trip can exceed the normal 1.2 s
// budget. Use a separate, bounded long poll; volume and RGB keep their
// short timeouts, and a failed poll still revokes the indication.
func (a *yamAPI) nextSpeech(ctx context.Context, model string) (*speechEvent, error) {
	api := *a
	if model == "mango" && a.slowClient != nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 2400*time.Millisecond)
		defer cancel()
		api.client = a.slowClient
	}
	var event *speechEvent
	err := api.requestContext(ctx, "POST", "/speech/next", map[string]any{}, &event)
	if err != nil {
		return nil, err
	}
	// A disconnected IOHub or a partial frame yields JSON null. Do not
	// keep drawing from a stale idle snapshot while the receiver is active.
	if model == "mango" && event == nil {
		return &speechEvent{Phase: "unavailable"}, nil
	}
	return event, nil
}

func runControlLoop(ctx context.Context, c *sharedController, api *yamAPI, cfg controlsConfig, groupEvents <-chan groupMessage, buttonEvents <-chan struct{}, bridge *groupBridge) error {
	defer func() {
		stop, done := context.WithTimeout(context.Background(), time.Second)
		defer done()
		c.close(stop)
	}()
	type speechDelivery struct {
		event   speechEvent
		handled chan struct{}
	}
	events := make(chan speechDelivery, 8)
	speechDone := make(chan struct{})
	if cfg.Voice || cfg.Ducking || cfg.LEDs {
		go func() {
			defer close(speechDone)
			for ctx.Err() == nil {
				started := time.Now()
				event, err := api.nextSpeech(ctx, c.device.Model)
				if c.device.Model == "mango" && (err != nil || time.Since(started) > 1200*time.Millisecond) {
					aliceButtonDebug("speech: poll ms=%d ok=%t timeout=%t", time.Since(started).Milliseconds(), err == nil, errors.Is(err, context.DeadlineExceeded))
				}
				if err == nil && event != nil {
					delivery := speechDelivery{event: *event}
					// Luna has one claim slot per plugin. A subsequent poll
					// returning idle or a different request would invalidate
					// this final before the control loop can claim it.
					if cfg.Voice && event.Final && !event.InitialSnapshot && event.RequestID != "" {
						delivery.handled = make(chan struct{})
					}
					select {
					case events <- delivery:
					case <-ctx.Done():
						return
					}
					if delivery.handled != nil {
						select {
						case <-delivery.handled:
						case <-ctx.Done():
							return
						}
					}
				}
				if err != nil {
					select {
					case events <- speechDelivery{event: speechEvent{Phase: "unavailable"}}:
					case <-ctx.Done():
						return
					}
					select {
					case <-time.After(time.Second):
					case <-ctx.Done():
						return
					}
				}
			}
		}()
	} else {
		close(speechDone)
	}
	defer func() { <-speechDone }()
	lastError := time.Time{}
	report := func(err error) {
		if err != nil && time.Since(lastError) > 30*time.Second {
			fmt.Println("shared controls: operation unavailable (details intentionally redacted)")
			aliceButtonDebug("control: operation failed: %v", err)
			lastError = time.Now()
		}
	}
	var streetEvents chan streetClick
	if cfg.streetButton && c.device.Model == "mango" && c.native != nil {
		streetEvents = make(chan streetClick, 1)
		go c.watchStreet(ctx, api, streetEvents)
	}
	interval := controlsTickInterval(c.device)
	next := time.NewTimer(interval)
	defer next.Stop()
	failures := 0
	for {
		select {
		case <-ctx.Done():
			return nil
		case m := <-groupEvents:
			if bridge != nil {
				step, done := context.WithTimeout(ctx, 4*time.Second)
				report(c.group(step, bridge, m, time.Now()))
				done()
			}
		case delivery := <-events:
			step, done := context.WithTimeout(ctx, 4*time.Second)
			err := c.speech(step, delivery.event, time.Now())
			done()
			if delivery.handled != nil {
				close(delivery.handled)
			}
			report(err)
		case press := <-streetEvents:
			step, done := context.WithTimeout(ctx, 1500*time.Millisecond)
			report(c.streetPress(step, press, time.Now()))
			done()
		case <-buttonEvents:
			step, done := context.WithTimeout(ctx, 4*time.Second)
			report(c.button(step, time.Now()))
			done()
		case <-next.C:
			now := time.Now()
			step, done := context.WithTimeout(ctx, 4*time.Second)
			err := c.tick(step, now)
			report(err)
			done()
			if err != nil {
				failures++
			} else {
				failures = 0
			}
			next.Reset(c.nextTickDelay(interval, failures, now, time.Now()))
		}
		if c.rendererUpdate != nil {
			c.rendererUpdate(c.rendererState(time.Now()))
		}
	}
}

// Do not add a full retry delay to the time already spent on D-Bus.
// While ducking, reserve room for the next Gain call and wake on expiry.
func (c *sharedController) nextTickDelay(interval time.Duration, failures int, started, now time.Time) time.Duration {
	delay := max(interval, controlsBackoff(failures))
	if c.cfg.Ducking && !c.duckUntil.IsZero() {
		deadline := min(c.duckUntil.Sub(now), 2*time.Second-now.Sub(started))
		delay = min(delay, max(50*time.Millisecond, deadline))
	}
	return delay
}

// controlsBackoff spaces retries after a failed control tick: one lost reply
// should not keep the loop hammering a wedged receiver.
func controlsBackoff(failures int) time.Duration {
	switch {
	case failures <= 0:
		return 0
	case failures == 1:
		return 500 * time.Millisecond
	case failures == 2:
		return time.Second
	case failures == 3:
		return 2 * time.Second
	default:
		// Stay below the 4.5 s ducking lease so a delayed renewal cannot
		// let the lease expire while the control loop is backing off.
		return 4 * time.Second
	}
}

// controlsVolume keeps one station-volume owner per host. Luna invocations
// always use Luna, including configurations left by the old package backend.
// The package implementation remains available only for legacy YAM hosts.
func controlsVolume(ctx context.Context, api *yamAPI, d yamDevice, cfg controlsConfig) (volumeControl, error) {
	if !cfg.NativeVolume {
		return nil, nil
	}
	if orionDevice(d) {
		v, err := newOrionAmpVolume()
		if err != nil {
			return nil, err
		}
		fmt.Printf("station volume: the sender's slider sets the station volume via %s\n", v.Backend())
		return v, nil
	}
	backend := cfg.VolumeBackend
	isLuna := false
	if api != nil {
		_, err := lunaServerRoot(api.base)
		isLuna = err == nil
	}
	if isLuna {
		if backend == volumeBackendPackage || cfg.VolumeDependency != "" {
			fmt.Println("station volume: legacy package settings ignored on Luna; using Luna /api/volume")
		}
		backend = volumeBackendLuna
	} else if backend == "" {
		backend = volumeBackendPackage
	}
	switch backend {
	case volumeBackendLuna:
		// Luna is the only station-volume owner on this path. Its backend
		// handles hardware differences; a failed HTTP request must not trigger
		// a second, independent mixer write from the AirPlay plugin.
		v, err := newLunaControlVolume(api, d.Model == "yandexstation_2")
		if err != nil {
			return nil, err
		}
		if originalMini(d) && !volumeManagerListening() {
			if mixer, err := newALSAControlVolume(v); err == nil {
				mixed := &miniMixerWriteVolume{reader: v, mixer: mixer}
				fmt.Printf("station volume: Mini candidate: %s\n", mixed.Backend())
				return mixed, nil
			}
		}
		// A dead volume-manager port makes Luna's write slow, but Luna still
		// owns the logical level the station buttons, Alice and the sender
		// slider read. Writing the ALSA Master directly does not update that
		// level on these hosts, so the slider would jump back to the old value;
		// keep Luna as the only writer.
		fmt.Printf("station volume: the sender's slider sets the station volume via %s\n", v.Backend())
		return v, nil
	case volumeBackendPackage:
		var v volumeControl
		var err error
		if cfg.VolumeDependency != "" {
			v, err = findRuntimePackageVolume(ctx, api, cfg.VolumeDependency, d)
		} else {
			exe, e := os.Executable()
			if e != nil {
				return nil, e
			}
			v, err = findPackageVolume(filepath.Dir(filepath.Dir(exe)), d)
		}
		if err == nil && v != nil {
			fmt.Printf("station volume: the sender's slider sets the station volume via %s\n", v.Backend())
		}
		return v, err
	default:
		return nil, errors.New("unknown volume backend")
	}
}
func controlsPreflight(ctx context.Context, api *yamAPI, d yamDevice, cfg *controlsConfig) error {
	var caps struct {
		Version        int  `json:"version"`
		Speech         bool `json:"speech"`
		LED            bool `json:"led"`
		Commands       bool `json:"commands"`
		NativePlayer   bool `json:"native_player"`
		AliceButton    bool `json:"alice_button"`
		StreetButton   bool `json:"play_pause_button"`
		StreetFiltered bool `json:"play_pause_filtered"`
	}
	needsSpeech := cfg.Voice || cfg.Ducking || cfg.LEDs
	if needsSpeech || cfg.NativePlayer {
		if err := api.requestContext(ctx, "GET", "/media", nil, &caps); err != nil {
			return fmt.Errorf("speech-enabled YAM required: %w", err)
		}
		if caps.Version != 1 || needsSpeech && !caps.Speech || cfg.Voice && !caps.Commands || cfg.LEDs && !caps.LED {
			return errors.New("missing YAM speech runtime capability/permission")
		}
	}
	if cfg.NativePlayer {
		// Stock firmware ships the Quasar CLI, emulators usually do not. A
		// missing optional handover must not take the whole receiver down.
		if _, err := lunaServerRoot(api.base); err == nil {
			if !caps.NativePlayer {
				cfg.NativePlayer = false
				fmt.Println("shared controls: native player disabled: Luna native-player capability unavailable")
			}
		} else if st, err := os.Stat(quasarCLIPath); err != nil || st.Mode()&0o111 == 0 {
			cfg.NativePlayer = false
			fmt.Println("shared controls: native player disabled: stock Quasar CLI not found")
		}
	}
	cfg.streetButton = d.Model == "mango" && caps.StreetButton && cfg.NativePlayer && caps.NativePlayer
	if d.Model == "mango" && cfg.NativePlayer {
		cfg.streetFiltered = cfg.streetButton && caps.StreetFiltered
		fmt.Printf("street: play/pause button enabled=%t filtered=%t\n", cfg.streetButton, cfg.streetFiltered)
	}
	if cfg.AliceButton {
		if !cfg.NativePlayer {
			cfg.AliceButton = false
			fmt.Println("shared controls: Alice button disabled: native player is off")
		} else if _, err := lunaServerRoot(api.base); err == nil {
			if !caps.AliceButton {
				cfg.AliceButton = false
				fmt.Println("shared controls: Alice button disabled: Luna input capability unavailable")
			}
		} else if !aliceButtonModels[d.Model] {
			cfg.AliceButton = false
			fmt.Printf("shared controls: Alice button disabled: not qualified for model %q\n", d.Model)
		} else if _, err := findAliceButtonEvent("/dev/input"); err != nil {
			cfg.AliceButton = false
			fmt.Println("shared controls: Alice button disabled: keypad not found")
		}
	}
	if cfg.NativeVolume {
		v, err := controlsVolume(ctx, api, d, *cfg)
		if err != nil {
			return err
		}
		if err = v.CheckWrite(ctx); err != nil {
			return err
		}
		if err = waitNativeVolume(ctx, v); err != nil {
			return fmt.Errorf("native volume preflight failed; receiver was not started: %w", err)
		}
	}
	return nil
}

// yamd starts this plugin before mediad publishes the native volume IPC:
// measured plugin start at T+16.2 s against mediad at T+16.5..24 s, so a cold
// boot raced the volume read and the whole service exited. Retry the read for a
// bounded window instead of leaving the station without AirPlay until a restart.
var (
	nativeVolumeReadyTimeout  = 60 * time.Second
	nativeVolumeRetryInterval = time.Second
)

func waitNativeVolume(ctx context.Context, v volumeControl) error {
	deadline := time.Now().Add(nativeVolumeReadyTimeout)
	reported := false
	for {
		_, err := v.GetVolume(ctx)
		if err == nil {
			return nil
		}
		if !reported {
			fmt.Printf("station volume: native volume is not ready yet: %v\n", err)
			reported = true
		}
		if !time.Now().Before(deadline) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(nativeVolumeRetryInterval):
		}
	}
}

// applyPanelSettings pushes the saved settings that can change while audio is
// playing. Spectrum colours, brightness, points, the black point and the
// equalizer layout are read by the renderer every frame. The audio equalizer
// and the timing mode are baked into the receiver command line at start, so
// they still need a restart.
func (c *sharedController) applyPanelSettings(cfg controlsConfig) error {
	if c.spectrum == nil {
		return nil
	}
	return configureSpectrum(c.device, cfg, c.spectrum)
}

// configureSpectrum applies the target's stock LED calibration and tuning.
// The colour matrix is only accepted for the Mini 2, where it was verified;
// all other models keep Luna's logical RGB profile untouched.
func configureSpectrum(d yamDevice, cfg controlsConfig, tap *spectrumTap) error {
	gain, profile, neutralBlack, swap := spectrumDefaults(d, cfg)
	floor, ceiling, saturation := spectrumComfort(d)
	lut := cfg.SpectrumPoints.lut()
	if cfg.SpectrumBlackFloor != nil {
		floor = *cfg.SpectrumBlackFloor
	}
	if cfg.SpectrumBlackFloor != nil {
		neutralBlack = true
	}
	if cfg.SpectrumSaturation > 0 {
		saturation = cfg.SpectrumSaturation
	}
	var blackColor *[3]float64
	if cfg.SpectrumBlackColor != "" {
		var rgb uint32
		if _, err := fmt.Sscanf(cfg.SpectrumBlackColor, "#%06x", &rgb); err != nil {
			return err
		}
		color := [3]float64{float64(rgb>>16&255) / 255, float64(rgb>>8&255) / 255, float64(rgb&255) / 255}
		blackColor = &color
	}
	// The per-band colours from 2.1.13 are accepted for compatibility but no
	// longer used: the equalizer changes brightness, not colour.
	eqIntensity := cfg.SpectrumEQIntensity
	if eqIntensity < .3 {
		eqIntensity = .3
	}
	if eqIntensity > 2 {
		eqIntensity = 2
	}
	configureSolidFloor(d, tap)
	tap.mu.Lock()
	if cfg.SpectrumMode == "lava" {
		if tap.lava == nil {
			tap.lava = &lavaAnimator{}
		}
		tap.lavaPanel = d.Model == "yandexstation_2"
	} else {
		tap.lava = nil
	}
	tap.eqMode = cfg.SpectrumMode == "eq"
	tap.eqIntensity = eqIntensity
	tap.ledLevel.Store(uint32(spectrumLEDLevel(cfg)))
	tap.brightness = cfg.SpectrumBrightness
	tap.gain = gain
	tap.lut = lut
	tap.neutralBlack = neutralBlack
	tap.swapRB = swap
	tap.blackFloor = floor
	tap.blackColor = blackColor
	tap.ceiling = ceiling
	tap.satBoost = saturation
	solidFloor := tap.solidFloor
	tap.mu.Unlock()
	if profile != "" {
		if d.Model != "yandexmini_2" {
			return errors.New("led_color_profile requires Mini 2")
		}
		matrix, e := loadLEDColorMatrix("/system/vendor/quasar/ledconfigs", profile)
		if e != nil {
			// Audio and the rest of the indication must survive a missing
			// vendor profile; only the colour correction is skipped.
			fmt.Fprintf(os.Stderr, "airplay spectrum: stock LED profile %s unavailable: %v\n", profile, e)
		} else {
			tap.mu.Lock()
			tap.matrix = matrix
			tap.mu.Unlock()
			fmt.Fprintf(os.Stderr, "airplay spectrum: stock LED colour profile %s\n", profile)
		}
	}
	fmt.Fprintf(os.Stderr, "airplay spectrum: brightness %.2f (0=default), white balance %.2f/%.2f/%.2f, neutral black %t, black floor %.2f, solid floor %.2f\n",
		cfg.SpectrumBrightness, gain[0], gain[1], gain[2], neutralBlack, floor, solidFloor)
	if lut != nil {
		fmt.Fprintln(os.Stderr, "airplay spectrum: per-point colour table active")
	}
	return nil
}

// spectrumComfort adapts the animation to the panel size. The Station 2 ring
// is 84 large RGBW dies with a diffuser, so full-scale white both blinds and
// clips; a black cover also must not leave AirPlay's ring completely dark.
func spectrumComfort(d yamDevice) (floor, ceiling, saturation float64) {
	ceiling, saturation = 1, 1
	switch d.Model {
	case "yandexstation_2":
		// A black cover keeps a faint violet glow; muted covers get more
		// saturation because the panel's diffuser washes yellow into white.
		floor, saturation = 0.07, 1.35
	case "plum", "yandexplum":
		// Lite 2 shows black artwork as true black by default; the owner wants
		// the same faint glow as Station 2 instead of a dead ring.
		floor = 0.07
	case "yandexmini", "YandexStationMini":
		// The six-zone logo used to go dark on black artwork. Keep a faint
		// neutral glow so the cover is still indicated.
		floor = 0.07
	}
	return floor, ceiling, saturation
}

// spectrumDefaults keeps the per-model choices in one place. A 2.1.3 config
// has no spectrum keys: Mini 2 still gets its stock red profile and BGR swap,
// and Lite 2 keeps the measured white balance until the user retunes it.
func spectrumDefaults(d yamDevice, cfg controlsConfig) (gain [3]float64, profile string, neutralBlack, swap bool) {
	gain = [3]float64{1, 1, 1}
	if cfg.SpectrumGainR > 0 {
		gain[0] = cfg.SpectrumGainR
	}
	if cfg.SpectrumGainG > 0 {
		gain[1] = cfg.SpectrumGainG
	}
	if cfg.SpectrumGainB > 0 {
		gain[2] = cfg.SpectrumGainB
	}
	if cfg.SpectrumGainR == 0 && cfg.SpectrumGainG == 0 && cfg.SpectrumGainB == 0 &&
		(d.Model == "plum" || d.Model == "yandexplum") {
		gain = [3]float64{1.5, 0.5, 0.71}
	}
	profile = cfg.LEDColorProfile
	if profile == "" && d.Model == "yandexmini_2" {
		profile = "red"
	}
	neutralBlack = d.Model != "yandexmini_2"
	swap = d.Model == "yandexmini_2"
	// Luna 0.2.26+ owns the stock matrix and the logical RGB contract for
	// Mini 2. Older Luna needs the plugin-side workaround; detect it instead
	// of assuming one release on both sides.
	if feature(d, "led.calibration.v1") {
		profile = ""
	}
	if feature(d, "led.color.logical-rgb.v1") {
		swap = false
	}
	return gain, profile, neutralBlack, swap
}
