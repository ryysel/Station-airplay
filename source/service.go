// Plum AirPlay for YAM. Copyright (c) 2026, GPL-3.0-or-later.
// Audio/metadata use upstream Shairport Sync; original Plum/Midi UI is retained.
// All LED/clock rendering goes through YAM's token-authenticated runtime API.
// Hardware UI writes are delegated to YAM; button events are read-only.
package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"
)

const (
	version             = "Station airplay 2.1.22"
	audioFIFO           = "/tmp/sps.fifo"
	spectrumFIFO        = "/tmp/sps-spectrum.fifo"
	metadataFIFO        = "/tmp/shairport-sync-ap2-metadata"
	controlMetadataFIFO = "/run/station-airplay/control-metadata"
	coverArtDir         = "/run/station-airplay/coverart"
	brightness          = 170
)

type yamAPI struct {
	base, token string
	tokenHeader string
	client      *http.Client
	// Luna rebuilds the plugin index while a service starts; /api/plugins can
	// take seconds on emulated hardware. Startup probes use a patient client so
	// they do not fail while that lock is held.
	slowClient *http.Client
}
type yamDevice struct {
	Model        string   `json:"model"`
	Architecture string   `json:"architecture"`
	Features     []string `json:"features"`
	Room         string   `json:"room"`
}

func newYAMAPI() (*yamAPI, error) {
	credentials, err := runtimeAPIEnvironment()
	if err != nil {
		return nil, err
	}
	u, err := url.Parse(credentials.url)
	if err != nil || u.Scheme != "http" || (u.Hostname() != "127.0.0.1" && u.Hostname() != "localhost" && u.Hostname() != "::1" && !ownAddress(u.Hostname())) {
		return nil, errors.New("runtime API URL must be a loopback or own-interface HTTP address")
	}
	// Authenticated traffic is local even when BetterYAM binds its LAN IP.
	// Never route it through an environment proxy or follow a redirect with
	// either runtime token header to a different endpoint.
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	checkRedirect := func(_ *http.Request, _ []*http.Request) error {
		return http.ErrUseLastResponse
	}
	client := &http.Client{
		Timeout:       1200 * time.Millisecond,
		Transport:     transport,
		CheckRedirect: checkRedirect,
	}
	slowClient := &http.Client{
		Timeout:       30 * time.Second,
		Transport:     transport,
		CheckRedirect: checkRedirect,
	}
	return &yamAPI{
		base:        strings.TrimRight(credentials.url, "/"),
		token:       credentials.token,
		tokenHeader: credentials.header,
		client:      client,
		slowClient:  slowClient,
	}, nil
}

// ownAddress: BetterYAM binds only the LAN address and passes it as
// YAM_API_URL. Traffic to an address of this host never leaves it.
func ownAddress(host string) bool {
	ip := net.ParseIP(host)
	if ip == nil {
		return false
	}
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return false
	}
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && n.IP.Equal(ip) {
			return true
		}
	}
	return false
}
func (a *yamAPI) request(method, path string, payload interface{}, dest interface{}) error {
	return a.requestContext(context.Background(), method, path, payload, dest)
}

// Do not retain response bodies for speech operations.
type claimStatusError int

func (e claimStatusError) Error() string { return fmt.Sprintf("speech claim HTTP %d", int(e)) }

func (a *yamAPI) requestContext(ctx context.Context, method, path string, payload interface{}, dest interface{}) error {
	var body io.Reader
	if payload != nil {
		j, e := json.Marshal(payload)
		if e != nil {
			return e
		}
		body = bytes.NewReader(j)
	}
	req, e := http.NewRequestWithContext(ctx, method, a.base+path, body)
	if e != nil {
		return e
	}
	req.Header.Set(a.tokenHeader, a.token)
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	client := a.client
	if path == "/device" || path == "/media" {
		client = a.slowClient
	}
	res, e := client.Do(req)
	if e != nil {
		return e
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		if path == "/command/cancel" {
			_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 4096))
			return claimStatusError(res.StatusCode)
		}
		b, _ := io.ReadAll(io.LimitReader(res.Body, 300))
		return fmt.Errorf("YAM %s HTTP %d: %s", path, res.StatusCode, string(b))
	}
	if dest != nil {
		return json.NewDecoder(res.Body).Decode(dest)
	}
	_, _ = io.Copy(io.Discard, res.Body)
	return nil
}
func (a *yamAPI) device() (yamDevice, error) {
	var d yamDevice
	err := a.request("GET", "/device", nil, &d)
	return d, err
}
func (a *yamAPI) leds(colors []string) error {
	return a.request("POST", "/led", map[string]interface{}{"colors": colors}, nil)
}
func (a *yamAPI) ledOff() error { return a.request("POST", "/led/off", map[string]interface{}{}, nil) }
func (a *yamAPI) time(s string) error {
	return a.request("POST", "/clock", map[string]interface{}{"time": s, "brightness": brightness}, nil)
}
func (a *yamAPI) segments(seg map[string]uint8) error {
	return a.request("POST", "/clock", map[string]interface{}{"segments": seg}, nil)
}

func (a *yamAPI) musicSegments(seg map[string]uint8, policy clockMusicPolicy) error {
	return a.request("POST", "/clock", map[string]interface{}{"segments": seg, "music": policy}, nil)
}
func (a *yamAPI) clockOff() error {
	return a.request("POST", "/clock", map[string]interface{}{"off": true}, nil)
}
func feature(d yamDevice, name string) bool {
	for _, f := range d.Features {
		if f == name {
			return true
		}
	}
	return false
}

// stationProfile is the per-model hardware layout. YAM reports the model and
// features; everything else the renderer and audio setup need lives here.
type stationProfile struct {
	// Set per invocation, not in the static model table. Survives shared
	// controls being disabled when the host lacks an optional capability.
	timingMode                     string
	eqConfigPath                   string
	pcm, receiverABI, airplayModel string
	outputRate                     int
	name                           string
	models                         []string
	leds                           int
	// First clock digit index: Plum numbers digits 0..3, Midi 1..4.
	digitBase int
	colon     []string
	// Quasar may keep running: audio goes through its shared dmix and the
	// station volume stays canonical (needs the station-volume package for
	// the sender's slider).
	quasarCoexist bool
	// mDNS host name Quasar already answers for, "<prefix>-<serial>"; avahi
	// reuses it without address records so the two responders do not loop.
	mdnsHostPrefix string
	// ui: YAM clock writes save Alice's frame and take the segments. LED
	// brightness writes detach her ring trigger. Hold both for the service
	// lifetime; audio still goes through the shared PCM.
	ui bool
	// sharedUI uses the controller's fresh playback/speech lease to own the
	// display, rather than the standalone renderer's service-lifetime UI.
	sharedUI bool
	// alsaLib: firmware ALSA preloaded into the ARMhf receiver so it joins
	// Quasar's dmix with the same alsa-lib. Empty means /usr/lib/libasound.so.2.
	alsaLib string
	// alsaRateConverter pins the converter for firmware ALSA builds whose
	// plugin directory does not exist on the device. empty keeps the firmware
	// default. The original Mini ships no /lib/linkplay_a98/alsa-lib, so its
	// external samplerate module can never be loaded.
	alsaRateConverter string
	// nvramHostID: Linkplay firmware publishes <prefix>-<mv_uuid> from
	// linkplayNvram, not the boot serial.
	nvramHostID bool
	// packagedDBus: the firmware has no dbus-daemon/dbus-send; run the
	// packaged ARMhf build for the private bus.
	packagedDBus bool
	// sharedControls: the packaged D-Bus profile shares the receiver control
	// API with the other ARMhf profiles. controlsPreflight still disables every
	// feature the host does not advertise, so an older Luna degrades instead of
	// failing the whole service.
	sharedControls bool
	// rtspPort is the AirPlay RTSP listen port. Zero means 5000, the shared
	// package default. Station 3 advertises 7000, the AirPlay 2 port iOS
	// already caches from the stock Orion receiver.
	rtspPort int
	// mdnsOwnAddresses: keep AirPlay off the p2p0 APIPA address. Orion's
	// platform mDNS also advertises 169.254; iOS tries that first and waits
	// ~60s for ARP/SYN timeout. Avahi allow-interfaces follows the default
	// route and deny-interfaces=p2p0, without taking the link down. The
	// responder keeps the stock hostname so the two stacks do not rename-loop.
	mdnsOwnAddresses bool
}

var (
	// Light 2 is ARMhf userspace on an AArch64 kernel. maind publishes
	// YandexLite-gen2-<device id>. /etc/asound.conf mixes on dmix_spk.
	plumProfile = stationProfile{name: "Yandex Station Light 2 AirPlay", models: []string{"yandexplum", "plum"}, leds: 3, digitBase: 0, colon: []string{"DH", "DL"}, pcm: "plug:dmix_spk", quasarCoexist: true, mdnsHostPrefix: "YandexLite-gen2", receiverABI: "armhf", airplayModel: "AudioAccessory5,1", ui: true}
	midiProfile = stationProfile{name: "Yandex Midi AirPlay", models: []string{"yandexmidi"}, leds: 24, digitBase: 1, quasarCoexist: true, mdnsHostPrefix: "yandex-station-midi", pcm: "speakers", receiverABI: "armhf", outputRate: 96000, ui: true, airplayModel: "AudioAccessory1,1"}
	// Shared audio-only profiles: no clock/RGB requirements, Alice stays running.
	mini2Profile      = stationProfile{name: "Yandex Mini 2 AirPlay", models: []string{"yandexmini_2"}, pcm: "default", quasarCoexist: true, mdnsHostPrefix: "yandexmini-2", receiverABI: "armhf", airplayModel: "AudioAccessory5,1"}
	plumSharedProfile = stationProfile{name: "Yandex Lite 2 AirPlay", models: []string{"yandexplum", "plum"}, pcm: "speakers", quasarCoexist: true, mdnsHostPrefix: "YandexLite-gen2", receiverABI: "armhf", airplayModel: "AudioAccessory5,1"}
	// Street uses the ARMhf receiver and the default speaker mixer.
	// Luna reports an RGB ring or just the logo, depending on the revision.
	mangoProfile = stationProfile{name: "Yandex Station Street AirPlay", models: []string{"mango"}, pcm: "default", quasarCoexist: true, mdnsHostPrefix: "yandex-station-street", receiverABI: "armhf", airplayModel: "AudioAccessory5,1"}
	profiles     = []stationProfile{mangoProfile, plumProfile, midiProfile, mini2Profile,
		{name: "Yandex Station 2 AirPlay", models: []string{"yandexstation_2"}, pcm: "plug:dmix_spk", quasarCoexist: true, mdnsHostPrefix: "yandex-station-gen2", receiverABI: "armhf", airplayModel: "AudioAccessory1,1"},
		// Station 3 (orion) reports its own model id. Like the original Mini it
		// ships no usable system D-Bus daemon, so run the packaged ARMhf one
		// behind its loader. sharedControls opens the same gate as Mini:
		// controlsPreflight still turns off whatever Luna does not advertise,
		// and a preflight failure keeps the audio receiver up.
		{name: "Yandex Station 3 AirPlay", models: []string{"yandexstation_3"}, pcm: "speakers", quasarCoexist: true, mdnsHostPrefix: "yandex-station-3", receiverABI: "armhf", airplayModel: "AudioAccessory5,1", packagedDBus: true, sharedControls: true, rtspPort: 7000, mdnsOwnAddresses: true},
		{name: "Yandex Mini 3 Pro AirPlay", models: []string{"yandexmini_3_pro"}, pcm: "speakers", quasarCoexist: true, mdnsHostPrefix: "Yandex-Station-Mini-3-Pro", receiverABI: "aarch64", airplayModel: "AudioAccessory5,1"},
		{name: "Yandex Mini 3 AirPlay", models: []string{"yandexmini3", "bergamot"}, pcm: "speakers", quasarCoexist: true, mdnsHostPrefix: "YandexMini3", receiverABI: "armhf", airplayModel: "AudioAccessory5,1"},
		{name: "Yandex Station Lite AirPlay", models: []string{"yandexmicro"}, pcm: "plug:dmix_spk", quasarCoexist: true, mdnsHostPrefix: "yandexmicro", receiverABI: "armhf", airplayModel: "AudioAccessory5,1"},
		// Mini (Amlogic AXG, Linkplay firmware): ARMhf userspace on an AArch64
		// kernel. Quasar's default is plug -> softvol "Master" -> dmix "dmixer"
		// on hw:0,0 at 48 kHz. Open softvol directly: this alsa-lib's plug loads
		// a libsamplerate converter that only resolves on Quasar's library path
		// (hw params fail with ENOENT). Station volume applies to AirPlay too.
		// Firmware alsa-lib lives under quasar/libs. No D-Bus on the firmware, so
		// the packaged daemon runs behind the packaged loader. On Luna 0.2.26
		// /media advertises speech, commands, native player and six RGB logo
		// LEDs, so the control bridge is qualified; the Alice-button transport is
		// not advertised and stays off.
		{name: "Yandex Station Mini AirPlay", models: []string{"yandexmini", "YandexStationMini"}, pcm: "softvol", quasarCoexist: true, mdnsHostPrefix: "yandexmini", receiverABI: "armhf", airplayModel: "AudioAccessory5,1", alsaLib: "/system/vendor/quasar/libs/libasound.so.2", alsaRateConverter: "linear", nvramHostID: true, packagedDBus: true, sharedControls: true},
	}
	// hw is the detected profile; verifyYAM sets it before anything renders.
	hw = plumProfile
)

func profileFor(model string) (stationProfile, bool) {
	for _, p := range profiles {
		for _, m := range p.models {
			if m == model {
				return p, true
			}
		}
	}
	return stationProfile{}, false
}

func quasarRunning() bool { return processExists("quasar_launcher2") || processExists("maind") }

// avahiConfig returns the avahi-daemon config for this model. With Quasar
// running (Midi) its own mDNS responder already publishes the address records
// as <prefix>-<serial>.local; a second responder with its own host name or
// address records keeps renaming forever. So avahi takes the same host name
// and only adds the AirPlay services.
func avahiConfig(root, st string, p stationProfile) (string, error) {
	if p.mdnsHostPrefix == "" || (p.pcm == "" && !quasarRunning()) {
		return filepath.Join(root, "config/avahi-daemon.conf"), nil
	}
	host, e := stockHost(p)
	if e != nil {
		return "", e
	}
	allow := "wlan0"
	if profileIsOrion(p) {
		if name, _ := primaryLAN(); name != "" {
			allow = name
		}
	}
	iface := fmt.Sprintf("allow-interfaces=%s\n", allow)
	aaaa := ""
	if p.mdnsOwnAddresses {
		iface += "deny-interfaces=p2p0\n"
		aaaa = "publish-aaaa-on-ipv4=no\npublish-a-on-ipv6=no\n"
	}
	conf := fmt.Sprintf(`[server]
host-name=%s
use-ipv4=yes
use-ipv6=no
%sdisallow-other-stacks=no
enable-dbus=yes
[wide-area]
enable-wide-area=no
[publish]
publish-hinfo=no
publish-workstation=no
publish-addresses=no
%s[rlimits]
`, host, iface, aaaa)
	path := filepath.Join(st, "avahi-daemon.conf")
	return path, os.WriteFile(path, []byte(conf), 0600)
}
func ensureFIFO(path string) (int, error) {
	fi, e := os.Lstat(path)
	if e == nil {
		if fi.Mode()&os.ModeNamedPipe == 0 || fi.Mode()&os.ModeSymlink != 0 {
			return -1, fmt.Errorf("unsafe existing FIFO path %s", path)
		}
	} else if os.IsNotExist(e) {
		if e = syscall.Mkfifo(path, 0600); e != nil && e != syscall.EEXIST {
			return -1, e
		}
	} else {
		return -1, e
	}
	fd, e := syscall.Open(path, syscall.O_RDWR|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	return fd, e
}
func processExists(program string) bool {
	ents, e := os.ReadDir("/proc")
	if e != nil {
		return false
	}
	for _, ent := range ents {
		if _, e := strconv.Atoi(ent.Name()); e != nil {
			continue
		}
		cmd, e := os.ReadFile("/proc/" + ent.Name() + "/cmdline")
		if e != nil || len(cmd) == 0 {
			continue
		}
		// Private libc loaders keep their own argv[0] in /proc/cmdline.
		for _, part := range bytes.Split(cmd, []byte{0}) {
			if filepath.Base(string(part)) == program {
				return true
			}
		}
	}
	return false
}
func preflight(p stationProfile) error {
	for _, program := range []string{"shairport-sync-ap2", "shairport-sync-ap2-aarch64", "shairport-sync", "airplayd", "nqptp"} {
		if processExists(program) {
			return fmt.Errorf("another AirPlay receiver (%s) is still running; stop it first", program)
		}
	}
	if !p.quasarCoexist && quasarRunning() {
		return errors.New("Quasar/Alice is running and may own ALSA. Stop it using the existing AirPlay-only procedure first")
	}
	port := profileRTSPPort(p)
	if p.pcm == "" && p.rtspPort == 0 {
		port = 7000
	}
	ln, e := net.Listen("tcp4", fmt.Sprintf(":%d", port))
	if e != nil {
		return fmt.Errorf("RTSP port %d occupied; stop the previous receiver: %w", port, e)
	}
	_ = ln.Close()
	return nil
}

type child struct {
	name string
	cmd  *exec.Cmd
}
type exitInfo struct {
	name string
	err  error
}

// runtimeEnv gives a child the package libraries while the firmware loader and
// libc stay authoritative. preload replaces the bundled ALSA where the shared
// mixer needs the firmware ABI.
func runtimeEnv(env []string, libs, preload string) []string {
	out := make([]string, 0, len(env)+2)
	for _, s := range env {
		if strings.HasPrefix(s, "LD_LIBRARY_PATH=") || strings.HasPrefix(s, "LD_PRELOAD=") {
			continue
		}
		out = append(out, s)
	}
	out = append(out, "LD_LIBRARY_PATH="+libs)
	if preload != "" {
		out = append(out, "LD_PRELOAD="+preload)
	}
	return out
}

func startChild(ctx context.Context, bin string, args []string, env []string, output ...io.Writer) (*child, error) {
	program := filepath.Base(bin)
	cmd := exec.Command(bin, args...)
	cmd.Env = env
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if len(output) != 0 {
		cmd.Stdout, cmd.Stderr = output[0], output[0]
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGTERM}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start %s: %w", program, err)
	}
	if len(output) == 0 {
		fmt.Printf("started %s pid=%d\n", program, cmd.Process.Pid)
	}
	return &child{name: program, cmd: cmd}, nil
}
func stopChildren(children []*child) {
	for i := len(children) - 1; i >= 0; i-- {
		c := children[i]
		if c != nil && c.cmd.Process != nil {
			_ = c.cmd.Process.Signal(syscall.SIGTERM)
		}
	}
	// Never wait indefinitely: YAM may stop the parent with SIGKILL.
	time.Sleep(350 * time.Millisecond)
	for i := len(children) - 1; i >= 0; i-- {
		c := children[i]
		if c != nil && c.cmd.Process != nil {
			_ = c.cmd.Process.Kill()
		}
	}
}

// Audio and metadata drive the existing segment display and ring visualizer.
type airplayState struct {
	sampleRate int
	meta       metadataParser
	status     string
	title      string

	volume            int
	volumeUntil       time.Time
	volumeDown        bool
	nativeVolumeKnown bool
	nativeClockVolume bool
	clockWaveStyle    string
	progress          progress
	pauseUntil        time.Time
	lastAudio         time.Time
	level             float64
	history           [4]float64
	bands             [8]float64
	peaks             [8]float64
	samples           int
	offset            int
	pcmWindow         [analysisWindowSize]float64
	pcmRightWindow    [analysisWindowSize]float64
	pcmCount          int
	pcmPartial        [4]byte
	pcmPartialN       int
	wave              [32]float64
	wavePos           int
	waveAverageDB     float64
	waveSmooth        float64
	waveInit          bool
	pcmFrames         uint64
	// senderVolume: a pvol arrived from the sender since the last forward to
	// the station volume (only used with the station-volume package).
	senderVolume bool
}

// showVolume overlays a station-side volume change (buttons, Alice, app).
func (s *airplayState) showVolume(percent int, now time.Time) {
	if percent == s.volume {
		return
	}
	s.volumeDown = percent < s.volume
	s.volume = percent
	s.volumeUntil = now.Add(1700 * time.Millisecond)
}

// inSession: an AirPlay stream is playing or paused, or a volume overlay shows.
func (s *airplayState) inSession(now time.Time) bool {
	return s.playing(now) || s.status == "paused" || now.Before(s.volumeUntil)
}

// FIFO playback has no durable UI claim: a sender may retain paused/playing
// metadata after stopping its output. Only actual PCM or a bounded volume
// change may hold the display away from Alice.
func (s *airplayState) pcmUIActive(now time.Time) bool {
	return now.Sub(s.lastAudio) < 1800*time.Millisecond || now.Before(s.volumeUntil)
}

func (s *airplayState) onMetadata(typ, code string, raw []byte, now time.Time) {
	if typ == "73736e63" {
		switch code {
		case "70766f6c": // ssnc/pvol: confirmed software volume
			parts := strings.Split(string(raw), ",")
			if len(parts) != 4 {
				return
			}
			for _, p := range parts {
				f, e := strconv.ParseFloat(strings.TrimSpace(p), 64)
				if e != nil || math.IsNaN(f) || math.IsInf(f, 0) {
					return
				}
			}
			v, _ := strconv.ParseFloat(strings.TrimSpace(parts[0]), 64)
			if v != -144 && (v < -30 || v > 0) {
				return
			}
			n := 0
			if v != -144 {
				n = int(math.Round((v + 30) * 100 / 30))
			}
			if n < 0 {
				n = 0
			}
			if n > 100 {
				n = 100
			}
			s.volume = n
			s.volumeUntil = now.Add(1700 * time.Millisecond)
			s.senderVolume = true
		case "70626567", "70666c73", "7072736d", "70726573": // pbeg, pfls, prsm, pres
			s.status = "playing"
			s.progress.resume(now)
		case "70617573": // paus
			s.status = "paused"
			s.progress.pause(now)
		case "70656e64": // pend
			s.status = "stopped"
			s.title = ""
			s.progress = progress{}
		case "70726772": // prgr RTP progress
			_ = s.progress.update(string(raw), now)
		}
	} else if typ == "636f7265" && code == "6d696e6d" { // core/minm title
		title := strings.TrimSpace(strings.ToValidUTF8(string(raw), ""))
		if title != "" && utf8.RuneCountInString(title) <= 250 && title != s.title {
			s.title = title
		}
	}
}

// analyzeWindow measures complete frequency ranges, rather than individual
// probe tones. Keep both channels until power calculation so opposite-phase
// stereo does not cancel the analyser.
func (s *airplayState) analyzeWindow() {
	s.analyzeFrequencyRanges()
	s.level = (s.history[0] + s.history[1] + s.history[2] + s.history[3]) * .25
	// Keep the original Plum waveform independent of the four-band LED spectrum.
	// The historical wave moves from the two center digits toward the edges.
	var sum float64
	for i, x := range s.pcmWindow {
		y := s.pcmRightWindow[i]
		sum += (x*x + y*y) * .5
	}
	rms := math.Sqrt(sum / float64(len(s.pcmWindow)))
	db := -100.0
	if rms > 1e-5 {
		db = 20 * math.Log10(rms)
	}
	waveLevel := 0.0
	if db > -58 {
		if !s.waveInit {
			s.waveAverageDB = db
			s.waveInit = true
		}
		s.waveAverageDB += (db - s.waveAverageDB) * .03
		waveLevel = .5 + (db-s.waveAverageDB)/11
	}
	waveLevel = math.Max(0, math.Min(1, waveLevel))
	if waveLevel >= s.waveSmooth {
		s.waveSmooth = waveLevel
	} else {
		s.waveSmooth = .8*s.waveSmooth + .2*waveLevel
	}
	s.wave[s.wavePos%len(s.wave)] = s.waveSmooth
	s.wavePos++
}
func (s *airplayState) audio(pcm []byte, now time.Time) {
	// The file PCM is explicitly constrained to S16_LE stereo. FIFO reads may
	// split a stereo frame, so preserve partial frames across
	// calls rather than treating each read as a new audio stream.
	rate := s.sampleRate
	if rate == 0 {
		rate = 48000
	}
	for _, value := range pcm {
		s.pcmPartial[s.pcmPartialN] = value
		s.pcmPartialN++
		if s.pcmPartialN < len(s.pcmPartial) {
			continue
		}
		s.pcmPartialN = 0
		s.pcmFrames++
		s.lastAudio = now
		l := float64(int16(binary.LittleEndian.Uint16(s.pcmPartial[:2])))
		r := float64(int16(binary.LittleEndian.Uint16(s.pcmPartial[2:])))
		s.pcmWindow[s.pcmCount] = l / 32768
		s.pcmRightWindow[s.pcmCount] = r / 32768
		s.pcmCount++
		if s.pcmCount == len(s.pcmWindow) {
			s.analyzeWindow()
			hop := analysisHop(rate)
			copy(s.pcmWindow[:], s.pcmWindow[hop:])
			copy(s.pcmRightWindow[:], s.pcmRightWindow[hop:])
			s.pcmCount = len(s.pcmWindow) - hop
		}
	}
}

func (s *airplayState) playing(now time.Time) bool {
	return s.status == "playing" || (s.status != "paused" && now.Sub(s.lastAudio) < 1800*time.Millisecond)
}
func (s *airplayState) rotate() {
	// Frequency bands are updated by PCM analysis; do not shift them like a marquee.
	s.offset++
}
func hsv(h, v float64) string {
	h = math.Mod(h, 360)
	if h < 0 {
		h += 360
	}
	if v < 0 {
		v = 0
	}
	if v > 1 {
		v = 1
	}
	c := v * .94
	x := c * (1 - math.Abs(math.Mod(h/60, 2)-1))
	var r, g, b float64
	switch {
	case h < 60:
		r, g = c, x
	case h < 120:
		r, g = x, c
	case h < 180:
		g, b = c, x
	case h < 240:
		g, b = x, c
	case h < 300:
		r, b = x, c
	default:
		r, b = c, x
	}
	return fmt.Sprintf("#%02X%02X%02X", int(r*255), int(g*255), int(b*255))
}

// ringFrame renders hw.leds colours: a volume bar, a dim pause pattern, or the
// spectrum (three bands spread around the ring; on the Plum one LED per band).
func (s *airplayState) ringFrame(now time.Time) []string {
	n := hw.leds
	frame := make([]string, n)
	if now.Before(s.volumeUntil) {
		for i := 0; i < n; i++ {
			level := float64(s.volume)*float64(n)/100 - float64(i)
			if level < 0 {
				level = 0
			}
			if level > 1 {
				level = 1
			}
			frame[i] = hsv(120-float64(s.volume)*1.2, level*.8)
		}
		return frame
	}
	for i := range frame {
		switch {
		case s.status == "paused" && i%2 == 1:
			frame[i] = "#082036"
		case s.status == "paused":
			frame[i] = "#061425"
		case !s.playing(now):
			frame[i] = "#000000"
		default:
			lv := s.history[i*3/n]
			v := .055 + math.Pow(lv, 1.3)*.9
			frame[i] = hsv(float64(s.offset)*10+float64(i)*360/float64(n)+190, v)
		}
	}
	return frame
}

// Four digits A..G numbered from hw.digitBase (Plum 0..3, Midi 1..4), plus the
// model's colon segments (Plum DH/DL; the Midi colon is drawn by YAM's time API).
var digitFont = map[rune]byte{
	'0': 0x3f, '1': 0x06, '2': 0x5b, '3': 0x4f, '4': 0x66, '5': 0x6d, '6': 0x7d, '7': 0x07, '8': 0x7f, '9': 0x6f,
	'A': 0x77, 'B': 0x7c, 'C': 0x39, 'D': 0x5e, 'E': 0x79, 'F': 0x71, 'G': 0x3d, 'H': 0x76, 'I': 0x06,
	'J': 0x1e, 'L': 0x38, 'N': 0x54, 'O': 0x5c, 'P': 0x73, 'R': 0x50, 'S': 0x6d, 'T': 0x78, 'U': 0x3e, 'Y': 0x6e,
	'-': 0x40, '_': 0x08, ' ': 0,
}

func segmentsFor(text string, colon bool) map[string]uint8 {
	runes := []rune(strings.ToUpper(text))
	for len(runes) < 4 {
		runes = append(runes, ' ')
	}
	result := map[string]uint8{}
	for i := 0; i < 4; i++ {
		mask := digitFont[runes[i]]
		for j := 0; j < 7; j++ {
			if mask&(1<<uint(j)) != 0 {
				result[segment('A'+rune(j), i)] = brightness
			}
		}
	}
	if colon {
		for _, c := range hw.colon {
			result[c] = brightness
		}
	}
	return result
}

// segment names part (A..G) of digit i (0..3) in the model's numbering.
func segment(part rune, i int) string { return fmt.Sprintf("%c%d", part, i+hw.digitBase) }
func (s *airplayState) display(now time.Time, tz *time.Location) (string, map[string]uint8) {
	if !s.nativeClockVolume && now.Before(s.volumeUntil) {
		if hw.sharedUI && s.volumeDown {
			return "", segmentsFor(fmt.Sprintf("%-4d", s.volume), false)
		}
		return "", segmentsFor(fmt.Sprintf("%4d", s.volume), false)
	}
	if s.status == "paused" {
		return "", segmentsFor("PAUS", false)
	}
	if s.playing(now) {
		result := map[string]uint8{}
		// Centered wave: horizontal G midlines are always present,
		// while A (top) and D (bottom) expand symmetrically on strong beats.
		// Inner digits react first, then the outer digits -> outward ripple.
		for digit, lag := range [4]int{3, 0, 0, 3} {
			idx := (s.wavePos - 1 - lag + len(s.wave)*2) % len(s.wave)
			lv := s.wave[idx]
			if s.clockWaveStyle == "bottom_up" {
				// Fill horizontal levels from bottom to top; retain the same
				// audio envelope and outward delay as the centered style.
				for level, part := range []rune{'D', 'G', 'A'} {
					strength := math.Max(0, math.Min(1, lv*3-float64(level)))
					value := uint8(math.Round(strength * float64(brightness)))
					if level == 0 && value < 6 {
						value = 6
					}
					if value > 0 {
						result[segment(part, digit)] = value
					}
				}
				continue
			}
			mid := uint8(math.Round(6 + lv*164))
			result[segment('G', digit)] = mid
			peak := math.Max(0, math.Min(1, (lv-.45)/.55))
			v := uint8(math.Round(peak * peak * float64(brightness)))
			if v > 0 {
				result[segment('A', digit)] = v
				result[segment('D', digit)] = v
			}
		}
		return "", result
	}
	return now.In(tz).Format("15:04"), nil
}
func clockZone() *time.Location {
	raw := strings.TrimSpace(os.Getenv("PLUM_TZ"))
	if raw == "" {
		if b, e := os.ReadFile("/data/shairport/tz"); e == nil {
			raw = strings.TrimSpace(string(b))
		}
	}
	if raw == "" {
		raw = "MSK-3"
	}
	i := 0
	for i < len(raw) && ((raw[i] >= 'A' && raw[i] <= 'Z') || (raw[i] >= 'a' && raw[i] <= 'z')) {
		i++
	}
	if i >= 3 && i < len(raw) {
		if n, e := strconv.Atoi(raw[i:]); e == nil && n >= -14 && n <= 14 {
			return time.FixedZone(raw[:i], -n*3600)
		}
	}
	if loc, e := time.LoadLocation(raw); e == nil {
		return loc
	}
	return time.Local
}
func readFD(fd int, visit func([]byte)) error {
	buf := make([]byte, 16384)
	for i := 0; i < 16; i++ {
		n, e := syscall.Read(fd, buf)
		if e == syscall.EAGAIN || e == syscall.EWOULDBLOCK || e == syscall.EINTR {
			return nil
		}
		if e != nil {
			return e
		}
		if n == 0 {
			return nil
		}
		visit(buf[:n])
	}
	return nil
}
func logAPIError(name string, e error, last *time.Time) {
	if e != nil && time.Since(*last) > 10*time.Second {
		fmt.Fprintf(os.Stderr, "YAM %s: %v\n", name, e)
		*last = time.Now()
	}
}

// detectProfile reads the model from YAM without touching hardware.
func detectProfile(api *yamAPI) (stationProfile, error) {
	d, e := api.device()
	if e != nil {
		return stationProfile{}, fmt.Errorf("YAM runtime API failed: %w", e)
	}
	p, ok := profileFor(d.Model)
	if !ok {
		return stationProfile{}, fmt.Errorf("YAM detected model %q; supported: Station Light 2 (plum), Station Midi", d.Model)
	}
	for _, f := range []string{"display.clock.segment.v1", "led.ring.rgb", fmt.Sprintf("led.ring.%d", p.leds)} {
		if !feature(d, f) {
			return stationProfile{}, fmt.Errorf("YAM profile missing %s for %s", f, p.name)
		}
	}
	return p, nil
}

// verifyYAM selects the profile (hw) and checks that the ring and clock accept writes.
func verifyYAM(api *yamAPI) error {
	p, e := detectProfile(api)
	if e != nil {
		return e
	}
	hw = p
	off := make([]string, hw.leds)
	for i := range off {
		off[i] = "#000000"
	}
	if e = api.leds(off); e != nil {
		return fmt.Errorf("YAM RGB ring preflight failed: %w", e)
	}
	if e = api.time(time.Now().In(clockZone()).Format("15:04")); e != nil {
		return fmt.Errorf("YAM clock preflight failed: %w", e)
	}
	return nil
}

// YAM starts enabled services while the HTTP router is still coming up;
// the boot hook may also be stopping Quasar at the same time. Retry preflight
// without touching hardware until both conditions have cleared.
func waitForReady(ctx context.Context, name string, timeout time.Duration, check func() error) error {
	deadline := time.Now().Add(timeout)
	var last error
	for {
		if err := check(); err == nil {
			return nil
		} else {
			last = err
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("%s did not become ready: %w", name, last)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(1 * time.Second):
		}
	}
}
func main() {
	// Packaged programs use an explicit loader; keep private libc off stock children.
	_ = os.Unsetenv("LD_LIBRARY_PATH")
	sharedAudio := flag.Bool("shared-audio", false, "use audio-only shared PCM on supported Plum devices; keep Alice running")
	controlsPath := flag.String("controls-config", "", "opt-in shared controls JSON (requires media-enabled YAM and receiver)")
	showVersion := flag.Bool("version", false, "print version and exit")
	worker := flag.Bool("eq-worker", false, "experimental AirPlay PCM equalizer worker")
	workerPCM := flag.String("eq-pcm", "", "firmware output PCM for equalizer worker")
	workerRate := flag.Int("eq-rate", 48000, "equalizer worker sample rate")
	flag.Parse()
	if flag.NArg() != 0 {
		fmt.Fprintln(os.Stderr, "station-airplay: unexpected positional arguments")
		os.Exit(2)
	}
	if *showVersion {
		fmt.Println(version)
		return
	}
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer cancel()
	if *worker {
		if *workerPCM == "" {
			fmt.Fprintln(os.Stderr, "eq-pcm required")
			os.Exit(2)
		}
		if err := eqWorker(ctx, *controlsPath, *workerPCM, *workerRate); err != nil {
			fmt.Fprintln(os.Stderr, "equalizer:", err)
			os.Exit(1)
		}
		return
	}
	// yamd 0.1.x does not set a parent-death signal on binary plugins. Retire
	// this service if its owning daemon disappears, before a replacement starts.
	go watchParent(ctx, cancel, os.Getppid(), os.Getppid)
	controls, err := loadControlsOptional(*controlsPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "controls configuration:", err)
		os.Exit(1)
	}
	if controls == nil && *controlsPath != "" {
		fmt.Fprintln(os.Stderr, "controls configuration not found, shared controls disabled:", *controlsPath)
	}
	if e := runWithControls(ctx, *sharedAudio, controls, *controlsPath); e != nil {
		fmt.Fprintln(os.Stderr, "station-airplay:", e)
		os.Exit(1)
	}
}
