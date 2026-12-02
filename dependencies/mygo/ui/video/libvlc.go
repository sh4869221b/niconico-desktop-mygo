//go:build mygo_libvlc && (windows || linux) && (amd64 || arm64)

package video

import (
	"errors"
	"fmt"
	"math"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/ebitengine/purego"
	"github.com/egoist/mygo/internal/media"
	"github.com/egoist/mygo/internal/scene"
	"github.com/egoist/mygo/ui"
)

type vlcAPI struct {
	version       func() string
	newInstance   func(int32, **byte) uintptr
	release       func(uintptr)
	newLocation   func(uintptr, string) uintptr
	releaseMedia  func(uintptr)
	newPlayer     func(uintptr) uintptr
	releasePlayer func(uintptr)
	setMedia      func(uintptr, uintptr)
	callbacks     func(uintptr, uintptr, uintptr, uintptr, uintptr)
	format        func(uintptr, uintptr, uintptr)
	play          func(uintptr) int32
	pause         func(uintptr, int32)
	stop          func(uintptr)
	state         func(uintptr) int32
	length        func(uintptr) int64
	time          func(uintptr) int64
	seek          func(uintptr, int64)
	seekable      func(uintptr) int32
	rate          func(uintptr, float32) int32
	volume        func(uintptr, int32) int32
	mute          func(uintptr, int32)
	getVolume     func(uintptr) int32
	getMute       func(uintptr) int32
}

type vlcSymbol struct {
	name string
	dest any
}

func bindVLC(lookup func(string) (uintptr, error), d *vlcStartup) (vlcAPI, error) {
	var a vlcAPI
	if err := bindVLCSymbols(lookup, []vlcSymbol{
		{"get_version", &a.version}, {"new", &a.newInstance}, {"release", &a.release},
		{"media_new_location", &a.newLocation}, {"media_release", &a.releaseMedia},
		{"media_player_new", &a.newPlayer}, {"media_player_release", &a.releasePlayer},
		{"media_player_set_media", &a.setMedia}, {"video_set_callbacks", &a.callbacks},
		{"video_set_format_callbacks", &a.format}, {"media_player_play", &a.play},
		{"media_player_set_pause", &a.pause}, {"media_player_stop", &a.stop},
		{"media_player_get_state", &a.state}, {"media_player_get_length", &a.length},
		{"media_player_get_time", &a.time}, {"media_player_set_time", &a.seek},
		{"media_player_is_seekable", &a.seekable}, {"media_player_set_rate", &a.rate},
		{"audio_set_volume", &a.volume}, {"audio_set_mute", &a.mute},
		{"audio_get_volume", &a.getVolume}, {"audio_get_mute", &a.getMute},
	}, true); err != nil {
		return vlcAPI{}, err
	}
	d.step("version-check")
	if version := a.version(); !strings.HasPrefix(version, "3.0.") {
		return vlcAPI{}, fmt.Errorf("LibVLC 3.0 is required (found %s)", version)
	}
	return a, nil
}

func bindVLCSymbols(lookup func(string) (uintptr, error), entries []vlcSymbol, required bool) error {
	for _, entry := range entries {
		name := "libvlc_" + entry.name
		addr, err := lookup(name)
		if err != nil {
			if required {
				return fmt.Errorf("LibVLC: %s: %w", name, err)
			}
			continue
		}
		purego.RegisterFunc(entry.dest, addr)
	}
	return nil
}

const (
	vlcOpening   = 1
	vlcBuffering = 2
	vlcPlaying   = 3
	vlcPaused    = 4
	vlcEnded     = 6
	vlcError     = 7
)

type vlcControls struct {
	started, paused, preparing, loop, muted bool
	volume, rate                            float64
	seek                                    uint64
	target                                  time.Duration
}

type vlcEngine struct {
	diagnostic *vlcStartup

	mu        sync.Mutex
	controls  vlcControls
	wake      func()
	status    media.State
	err       error
	position  time.Duration
	duration  time.Duration
	blocked   bool // a new frame and a compatible VLC clock are still due
	displays  uint64
	format    uintptr
	latest    vlcPicture
	shown     vlcPicture
	picture   media.Picture
	command   chan struct{}
	stop      chan struct{}
	closeOnce sync.Once
}

var vlcWorkers sync.WaitGroup

// OpenLibVLCURL opens a URL using a locally supplied LibVLC 3.0 installation.
// It uses the same MyGo video view as the operating system's media engine.
func OpenLibVLCURL(url, directory string) (*ui.VideoPlayer, error) {
	p, _, err := openLibVLCURL(url, directory, nil)
	return p, err
}

// OpenLibVLCURLDiagnostic is for local test media. The report contains only
// startup stages and fixed flags and is readable even when a native call stalls.
func OpenLibVLCURLDiagnostic(url, directory string) (*ui.VideoPlayer, func() string, error) {
	d := &vlcStartup{vlcStartupStatus: vlcStartupStatus{
		step: "queued", mrl: "unchecked", media: "unchecked", play: "waiting", state: "unknown",
		stats: "waiting", core: "unknown", catalog: "unchecked",
	}}
	return openLibVLCURL(url, directory, d)
}

func openLibVLCURL(url, directory string, d *vlcStartup) (*ui.VideoPlayer, func() string, error) {
	if url == "" || strings.ContainsRune(url, 0) {
		return nil, nil, errors.New("LibVLC: invalid media URL")
	}
	e := &vlcEngine{
		diagnostic: d,
		controls:   vlcControls{paused: true, rate: 1, volume: 1},
		status:     media.Loading, blocked: true, command: make(chan struct{}, 1), stop: make(chan struct{}),
	}
	id := nextVLCID()
	vlcSessions.Store(id, e)
	vlcWorkers.Go(func() {
		defer vlcSessions.Delete(id)
		e.run(id, url, directory)
	})
	var report func() string
	if d != nil {
		report = e.startupSummary
	}
	return ui.NewEngineVideoPlayer(e), report, nil
}

// WaitLibVLC waits for native teardown after the last playback window closes.
func WaitLibVLC() {
	vlcSessions.Range(func(_, value any) bool {
		_ = value.(*vlcEngine).Close()
		return true
	})
	vlcWorkers.Wait()
}

func (e *vlcEngine) run(id uintptr, url, directory string) {
	d := e.diagnostic
	d.step("dll-path")
	lookup, unload, err := loadVLC(directory, d)
	if err != nil {
		e.fail(err)
		return
	}
	defer unload()
	d.step("api-bind")
	a, err := bindVLC(lookup, d)
	if err != nil {
		e.fail(err)
		return
	}
	// Use software decode in this CPU-buffer experiment. Keep VLC's own
	// settings and on-screen title out of the measurement.
	args := []*byte{
		vlcArgument("--ignore-config"), vlcArgument("--avcodec-hw=none"),
		vlcArgument("--no-video-title-show"), vlcArgument("--no-osd"),
	}
	probe := d.bind(lookup)
	if d != nil {
		args = append(args, vlcArgument("--quiet"), vlcArgument("--stats"))
	}
	var pin runtime.Pinner
	for _, arg := range args {
		pin.Pin(arg)
	}
	d.step("instance-new")
	instance := a.newInstance(int32(len(args)), &args[0])
	pin.Unpin()
	if instance == 0 {
		e.fail(errors.New("LibVLC: initialization failed"))
		return
	}
	defer a.release(instance)
	d.checkModules(probe)

	d.step("media-new")
	m := a.newLocation(instance, url)
	if m == 0 {
		e.fail(errors.New("LibVLC: could not open the media URL"))
		return
	}
	defer a.releaseMedia(m)
	d.verifyMRL(probe, m, url)
	d.step("player-new")
	player := a.newPlayer(instance)
	if player == 0 {
		e.fail(errors.New("LibVLC: could not create a media player"))
		return
	}
	defer func() {
		a.stop(player)
		a.releasePlayer(player)
	}()
	d.step("media-set")
	a.setMedia(player, m)
	d.verifyMedia(probe, player, m, a.releaseMedia)
	d.step("callbacks-set")
	cb := vlcCallbacks()
	a.callbacks(player, cb.lock, 0, cb.display, id)
	a.format(player, cb.setup, cb.cleanup)

	d.step("waiting-start")
	p := vlcPlayback{a: a, probe: probe, media: m, player: player, startup: true, volume: -1, rate: 1}
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-e.stop:
			return
		default:
		}
		select {
		case <-e.stop:
			return
		case <-e.command:
		case <-ticker.C:
		}
		if err := p.update(e, time.Now()); err != nil {
			e.fail(err)
			return
		}
	}
}

func vlcArgument(s string) *byte { return &append([]byte(s), 0)[0] }

type vlcPlayback struct {
	a                vlcAPI
	probe            vlcStartupAPI
	media            uintptr
	player           uintptr
	started, startup bool
	startAfter       uint64
	volume           int32
	muted            bool
	checkAudioAt     time.Time
	nextSample       time.Time
	sampleUntil      time.Time
	rate             float64
	handledSeek      uint64
	seek             *vlcSeek
}

type vlcSeek struct {
	target   time.Duration
	deadline time.Time
	issued   bool
	near     bool
	after    uint64
}

func (p *vlcPlayback) update(e *vlcEngine, now time.Time) error {
	e.mu.Lock()
	c, displays, failure := e.controls, e.displays, e.err
	e.mu.Unlock()
	if failure != nil {
		return failure
	}
	if !c.started {
		return nil
	}

	a, player, d := p.a, p.player, e.diagnostic
	if !p.started {
		d.step("preplay-state")
	}
	state := a.state(player)
	if d != nil && p.started && (p.startup || now.Before(p.sampleUntil)) &&
		(!now.Before(p.nextSample) || p.startup && displays > p.startAfter || state == vlcError) {
		d.sample(p.probe, p.media, state)
		p.nextSample = now.Add(250 * time.Millisecond)
	}
	if c.seek != p.handledSeek {
		p.handledSeek = c.seek
		p.seek = &vlcSeek{target: c.target, deadline: now.Add(18 * time.Second)}
	}
	if state == vlcEnded && (p.seek != nil && !p.seek.issued || c.loop && p.seek == nil) {
		a.stop(player)
		p.started, p.startup, p.volume = false, true, -1
		e.mu.Lock()
		e.blocked = true
		p.startAfter = e.displays
		e.mu.Unlock()
		state = a.state(player)
	}
	if state == vlcError {
		return errors.New("LibVLC: playback failed")
	}

	// Preparing the first frame and refreshing a paused seek both require
	// decoding while the UI can still be paused. Keep those intervals silent.
	muted := c.muted || c.preparing || p.seek != nil
	volume := int32(math.Round(c.volume * 100))
	if muted {
		volume = 0
	}
	if p.volume != volume || p.muted != muted || !now.Before(p.checkAudioAt) {
		if !p.started {
			d.step("audio-prepare")
		}
		mute := int32(0)
		if muted {
			mute = 1
		}
		// Adaptive HLS can replace the audio output along with a rendition.
		// Recheck the current output even if the view's controls did not change.
		if a.getMute(player) != mute {
			a.mute(player, mute)
		}
		if a.getVolume(player) != volume {
			a.volume(player, volume)
		}
		p.volume, p.muted, p.checkAudioAt = volume, muted, now.Add(200*time.Millisecond)
	}
	if !p.started {
		d.step("play")
		if a.play(player) != 0 {
			d.update(func(s *vlcStartupStatus) { s.play = "rejected" })
			return errors.New("LibVLC: could not start playback")
		}
		d.update(func(s *vlcStartupStatus) { s.play, s.step = "accepted", "input" })
		p.started = true
		return nil
	}
	if p.rate != c.rate && a.rate(player, float32(c.rate)) == 0 {
		p.rate = c.rate
	}

	at, duration := vlcDuration(a.time(player)), vlcDuration(a.length(player))
	seek := p.seek
	if seek != nil {
		if !now.Before(seek.deadline) || state == vlcEnded && seek.issued {
			return errors.New("LibVLC: the seek did not produce a frame near the requested position")
		}
		if !seek.issued && (state == vlcPlaying || state == vlcPaused) && a.seekable(player) != 0 {
			if duration > 0 {
				seek.target = min(seek.target, max(0, duration-250*time.Millisecond))
			}
			a.seek(player, seek.target.Milliseconds())
			seek.issued = true
			if state == vlcPaused {
				a.pause(player, 0)
			}
			return nil
		}
		if seek.issued && state == vlcPlaying && at >= 0 &&
			at >= seek.target-time.Second && at <= seek.target+1500*time.Millisecond {
			if !seek.near {
				// The clock can jump before the display thread has delivered a
				// new frame. Wait for a later display callback as well.
				seek.near, seek.after = true, displays
			} else if displays > seek.after {
				p.seek = nil
			}
		}
	}
	if displays > p.startAfter && p.seek == nil {
		if d != nil && p.startup {
			d.step("frame")
			// VLC publishes its statistics asynchronously after the first callback.
			p.sampleUntil = now.Add(time.Second)
		}
		p.startup = false
	}
	shouldPause := (c.paused || c.preparing) && !p.startup && p.seek == nil
	switch {
	case shouldPause && state == vlcPlaying:
		a.pause(player, 1)
	case !shouldPause && state == vlcPaused:
		a.pause(player, 0)
	}
	e.publish(c, state, at, duration, p.startup || p.seek != nil)
	return nil
}

func vlcDuration(ms int64) time.Duration {
	if ms < 0 || ms > math.MaxInt64/int64(time.Millisecond) {
		return -1
	}
	return time.Duration(ms) * time.Millisecond
}

func (e *vlcEngine) publish(c vlcControls, state int32, at, duration time.Duration, waiting bool) {
	e.mu.Lock()
	if duration > 0 {
		e.duration = duration
	}
	if c.seek != e.controls.seek || e.err != nil {
		e.mu.Unlock()
		return
	}
	status := media.Ready
	switch {
	case state == vlcEnded:
		status, at = media.Ended, e.duration
	case e.displays == 0:
		status = media.Loading
	case waiting || state == vlcBuffering || state == vlcOpening:
		status = media.Buffering
	}
	requestFrame := status != e.status || waiting != e.blocked
	if !waiting && at >= 0 {
		e.position = at
	}
	e.status, e.blocked = status, waiting
	wake := e.wake
	e.mu.Unlock()
	if requestFrame && wake != nil {
		wake()
	}
}

func (e *vlcEngine) fail(err error) {
	e.mu.Lock()
	e.status, e.err, e.blocked = media.Failed, err, true
	wake := e.wake
	e.mu.Unlock()
	if wake != nil {
		wake()
	}
}

func (e *vlcEngine) change(fn func(*vlcControls)) {
	e.mu.Lock()
	fn(&e.controls)
	e.mu.Unlock()
	e.signal()
}

func (e *vlcEngine) signal() {
	select {
	case e.command <- struct{}{}:
	default:
	}
}

func (e *vlcEngine) SetWake(wake func()) {
	e.mu.Lock()
	e.wake = wake
	e.mu.Unlock()
}

func (e *vlcEngine) State() (media.State, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.status, e.err
}

func (e *vlcEngine) Frame(time.Time) (media.Picture, bool, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	changed := !e.blocked && e.latest.seq > e.shown.seq
	if changed {
		e.shown, e.latest = e.latest, e.shown
		f := e.shown
		matrix := scene.BT601
		if f.w >= 1280 || f.h > 576 {
			matrix = scene.BT709
		}
		surface := &scene.Surface{
			Format: scene.SurfaceNV12, Matrix: matrix,
			Planes: [2]scene.Plane{
				{Pix: f.y, Stride: f.w},
				{Pix: f.uv, Stride: 2 * ((f.w + 1) / 2)},
			},
		}
		e.picture = media.Picture{Surface: surface, W: f.w, H: f.h, RGBA: func(dst []byte) []byte {
			return surface.RGBA(dst, f.w, f.h)
		}}
	}
	return e.picture, changed, e.shown.seq != 0
}

func (e *vlcEngine) Interval() time.Duration { return 0 }

func (e *vlcEngine) Size() (int, int) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.shown.w, e.shown.h
}

func (e *vlcEngine) Duration() time.Duration {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.duration
}

func (e *vlcEngine) Position() time.Duration {
	at, _ := e.ConfirmedPosition()
	return at
}

func (e *vlcEngine) ConfirmedPosition() (time.Duration, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.position, !e.blocked && e.shown.seq != 0 && e.err == nil
}

func (e *vlcEngine) PrepareStart(at time.Duration) {
	e.mu.Lock()
	e.controls.started, e.controls.preparing = true, true
	if at > 0 {
		e.controls.seek++
		e.controls.target = at
	}
	e.mu.Unlock()
	e.signal()
}

func (e *vlcEngine) PresentStart() {
	e.change(func(c *vlcControls) { c.preparing = false })
}

func (e *vlcEngine) Play() {
	e.change(func(c *vlcControls) { c.started, c.paused = true, false })
}

func (e *vlcEngine) Pause() {
	e.change(func(c *vlcControls) { c.paused = true })
}

func (e *vlcEngine) Seek(at time.Duration) {
	e.mu.Lock()
	e.controls.seek++
	e.controls.target, e.blocked = at, true
	e.mu.Unlock()
	e.signal()
}

func (e *vlcEngine) SetLoop(loop bool) {
	e.change(func(c *vlcControls) { c.loop = loop })
}

func (e *vlcEngine) SetRate(rate float64) {
	e.change(func(c *vlcControls) { c.rate = rate })
}

func (e *vlcEngine) SetVolume(volume float64) {
	e.change(func(c *vlcControls) { c.volume = volume })
}

func (e *vlcEngine) SetMuted(muted bool) {
	e.change(func(c *vlcControls) { c.muted = muted })
}

func (e *vlcEngine) Close() error {
	e.SetWake(nil)
	e.closeOnce.Do(func() { close(e.stop) })
	return nil
}
