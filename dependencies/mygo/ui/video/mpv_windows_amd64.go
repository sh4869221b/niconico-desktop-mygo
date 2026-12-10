//go:build mygo_experiment_mpv

package video

import (
	"errors"
	"fmt"
	"math"
	"runtime"
	"strconv"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"github.com/egoist/mygo/internal/gpu/d3d11/device"
	"github.com/egoist/mygo/internal/media"
	"github.com/egoist/mygo/ui"
)

// D3D11MPVStats carries decoded and rendered state. FirstPresented marks the
// first picture reported as shown by MyGo, while Rendered counts GPU writes.
type D3D11MPVStats struct {
	GPU                                  MPVFixturePath
	Epochs                               MPVEpochEvidence
	Version, Decoder, AudioOut, VideoOut string
	FirstPresented                       bool
	RasterRequests                       uint64
	MarkerRed, MarkerBlue                bool
	AudioSamples                         int
	MinAudioPTS, MaxAudioPTS             time.Duration
	Rendered                             uint64
	Width, Height                        int
	SourceWidth, SourceHeight            int
	Position, AudioPTS, AVSync           time.Duration
	AudioClock, AVSyncKnown              bool
	Volume                               float64
	Muted                                bool
	DecoderDrops, OutputDrops            int64
}

// MPVFixturePlayback is the diagnostic's only public entry. The caller owns
// the generated loopback HLS listener and closes the player before waiting on Done.
type MPVFixturePlayback struct {
	Player   *ui.VideoPlayer
	Stats    func() D3D11MPVStats
	Terminal func() MPVTerminal
	Done     <-chan struct{}
}

func OpenD3D11MPVFixture(port uint16, dll string) (*MPVFixturePlayback, error) {
	return openMPVFixture(port, dll, "", false)
}

// OpenD3D11MPVGPUFixture accepts only the three diagnostic decoder policies.
func OpenD3D11MPVGPUFixture(port uint16, dll, policy string) (*MPVFixturePlayback, error) {
	if policy != "d3d11va" && policy != "d3d11va-copy" && policy != "no" {
		return nil, errors.New("libmpv: invalid hardware policy")
	}
	return openMPVFixture(port, dll, policy, false)
}

// OpenD3D11MPVEOSFixture uses the same native hardware route as the GPU
// control, and samples only a generated corner marker across the four phases.
func OpenD3D11MPVEOSFixture(port uint16, dll string) (*MPVFixturePlayback, error) {
	return openMPVFixture(port, dll, "d3d11va", true)
}

func openMPVFixture(port uint16, dll, policy string, epochs bool) (*MPVFixturePlayback, error) {
	if port == 0 {
		return nil, errors.New("libmpv: invalid fixture port")
	}
	url := fmt.Sprintf("http://127.0.0.1:%d/master.m3u8", port)
	e, err := newMPVEngine(url, dll, policy, epochs, nil)
	if err != nil {
		return nil, err
	}
	return &MPVFixturePlayback{ui.NewEngineVideoPlayer(e), e.diagnostics, e.terminalSnapshot, e.done}, nil
}

type mpvEngine struct {
	api                    *mpvAPI
	handle                 uintptr // MyGo thread
	render, id             uintptr
	dev, ctx               uintptr
	url                    string
	startAt                time.Duration
	loaded                 bool // MyGo thread
	clientWake, stop, done chan struct{}
	renderWake, stopRender chan struct{}

	// Only the render worker accesses the immediate context and unpublished slot.
	guest                 *guestMPV
	epochFixture          bool
	epochStart, epochLast time.Time // render worker only
	markerAttempts        [3]uint8
	lastMarkerPosition    [3]time.Duration
	gpuFixture            bool
	lease                 *device.Lease
	consumer              device.MPVConsumer
	decode, lastAvailable MPVDecodeSample // cached under mu
	seekWrites            uint64
	drawPending           bool
	ring                  [ringSize]sharedFrame

	mu                              sync.Mutex
	wake                            func()
	closed, started, buffering, eof bool
	seeking, seekPending, restarted bool
	seekAt                          time.Duration
	positionKnown                   bool
	width, height                   int
	duration                        time.Duration
	err                             error
	stats                           D3D11MPVStats
	terminal                        MPVTerminal
	latest, shown                   int
	shownSerial                     uint64
}

var (
	mpvClients sync.Map // uintptr → *mpvEngine, shared by the two callbacks
	mpvID      atomic.Uint64
	mpvWake    = sync.OnceValue(func() uintptr {
		return syscall.NewCallback(func(id uintptr) uintptr {
			if value, ok := mpvClients.Load(id); ok {
				select {
				case value.(*mpvEngine).clientWake <- struct{}{}:
				default:
				}
			}
			return 0
		})
	})
	mpvRenderWake = sync.OnceValue(func() uintptr {
		return syscall.NewCallback(func(id uintptr) uintptr {
			if value, ok := mpvClients.Load(id); ok {
				value.(*mpvEngine).wakeRenderer()
			}
			return 0
		})
	})
)

type MPVFixtureSetupError struct {
	Stage string
	Path  MPVFixturePath
}

func (f *MPVFixtureSetupError) Error() string { return "libmpv fixture setup: " + f.Stage }

func newMPVEngine(url, dll, policy string, epochs bool, guest *guestMPV) (engine *mpvEngine, setupErr error) {
	stage := "pinned-library"
	var e *mpvEngine
	if policy != "" {
		defer func() {
			if setupErr == nil {
				return
			}
			report := &MPVFixtureSetupError{Stage: stage}
			if e != nil {
				report.Path = e.stats.GPU
			}
			setupErr = report
		}()
	}
	a, err := loadMPV(dll)
	if err != nil {
		return nil, err
	}
	e = &mpvEngine{api: a, url: url, latest: -1, shown: -1, id: uintptr(mpvID.Add(1)),
		clientWake: make(chan struct{}, 1), stop: make(chan struct{}), done: make(chan struct{}),
		renderWake: make(chan struct{}, 1), stopRender: make(chan struct{})}
	ready := false
	defer func() {
		if !ready {
			e.releaseRender()
			if e.handle != 0 {
				mpvCall(a.terminate, e.handle)
			}
			syscall.FreeLibrary(a.dll)
		}
	}()
	e.gpuFixture = policy != ""
	e.epochFixture = epochs
	e.guest = guest
	if policy == "" {
		policy = "d3d11va"
	}
	stage = "initialize-client"
	if err := e.initClient(policy, "wasapi"); err != nil {
		return nil, err
	}
	if e.gpuFixture {
		stage = "selected-window-adapter"
		e.dev, e.ctx, e.lease, e.stats.GPU.Selected, e.stats.GPU.Producer, err = device.NewMPVOnWindowAdapter()
		if err != nil {
			return nil, err
		}
		e.stats.GPU.H264NV12Capability = device.MPVH264NV12(e.dev)
	} else {
		var warp bool
		if e.dev, e.ctx, warp, err = device.NewForVideo(); err != nil {
			return nil, err
		}
		if warp {
			// A GPU without the D3D11 video API can still render software-decoded
			// frames. Use the same adapter selection as the window renderer.
			free(&e.ctx)
			free(&e.dev)
			if e.dev, e.ctx, err = device.NewOnGPU(); err != nil {
				return nil, fmt.Errorf("libmpv: 共有映像に対応する D3D11 デバイスが必要です: %w", err)
			}
		}
	}
	device.ProtectContext(e.dev)
	stage = "d3d11-render-context"
	if err := e.createRenderContext(); err != nil {
		return nil, err
	}
	stage = "observe-properties"
	if err := e.observe(); err != nil {
		return nil, err
	}
	mpvClients.Store(e.id, e)
	mpvCall(a.wakeup, e.handle, mpvWake(), e.id)
	mpvCall(a.renderWakeup, e.render, mpvRenderWake(), e.id)
	go e.readEvents(e.handle)
	go e.renderLoop()
	select {
	case e.clientWake <- struct{}{}:
	default:
	}
	ready = true
	return e, nil
}

func (e *mpvEngine) initClient(decoder, audio string) error {
	a := e.api
	if e.handle = mpvCall(a.create); e.handle == 0 {
		return errors.New("libmpv: プレーヤーを作成できません")
	}
	for _, option := range [][2]string{
		{"vo", "libmpv"}, {"hwdec", decoder}, {"pause", "yes"}, {"ao", audio},
		{"video-sync", "audio"}, {"video-timing-offset", "0"}, {"audio-fallback-to-null", "no"},
		{"config", "no"}, {"load-scripts", "no"}, {"ytdl", "no"}, {"terminal", "no"},
		{"sub-auto", "no"}, {"audio-file-auto", "no"}, {"keep-open", "yes"}, {"hr-seek", "yes"},
	} {
		name, _ := syscall.BytePtrFromString(option[0])
		value, _ := syscall.BytePtrFromString(option[1])
		if err := mpvCheck(option[0], int32(mpvCall(a.setOption, e.handle, uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(value))))); err != nil {
			return err
		}
	}
	if err := mpvCheck("initialize", int32(mpvCall(a.initialize, e.handle))); err != nil {
		return err
	}
	return nil
}

func (e *mpvEngine) createRenderContext() error {
	apiName := [6]byte{'d', '3', 'd', '1', '1', 0}
	dev := e.dev // mpv_d3d11_init_params
	params := [...]mpvRenderParam{{mpvParamAPIType, unsafe.Pointer(&apiName[0])}, {mpvParamD3D11Device, unsafe.Pointer(&dev)}, {}}
	if err := mpvCheck("D3D11 render context", int32(mpvCall(e.api.renderCreate, uintptr(unsafe.Pointer(&e.render)), e.handle, uintptr(unsafe.Pointer(&params[0]))))); err != nil {
		return err
	}
	return nil
}

func (e *mpvEngine) renderTarget(tex uintptr) int32 {
	// tex is mpv_d3d11_fbo.texture.
	params := [...]mpvRenderParam{{mpvParamD3D11FBO, unsafe.Pointer(&tex)}, {}}
	return int32(mpvCall(e.api.render, e.render, uintptr(unsafe.Pointer(&params[0]))))
}

func (e *mpvEngine) command(operation string, args ...string) {
	if e.handle == 0 {
		return
	}
	argv := make([]*byte, len(args)+2)
	argv[0], _ = syscall.BytePtrFromString(operation)
	for i, s := range args {
		p, err := syscall.BytePtrFromString(s)
		if err != nil {
			e.fail(errors.New("libmpv: 無効な操作引数"))
			return
		}
		argv[i+1] = p
	}
	if err := mpvCheck(operation, int32(mpvCall(e.api.command, e.handle, 0, uintptr(unsafe.Pointer(&argv[0]))))); err != nil {
		e.fail(err)
	}
}

func (e *mpvEngine) wakeView() {
	e.mu.Lock()
	wake := e.wake
	e.mu.Unlock()
	if wake != nil {
		wake()
	}
}

func (e *mpvEngine) SetWake(wake func()) {
	e.mu.Lock()
	e.wake = wake
	e.mu.Unlock()
}

func (e *mpvEngine) PrepareStart(d time.Duration) { e.startAt = d }

func (e *mpvEngine) PresentStart() {
	e.mu.Lock()
	e.stats.FirstPresented = true
	if g := e.guest; g != nil {
		g.First(&g.Data.FirstPicture, g.now())
	}
	e.mu.Unlock()
}

func (e *mpvEngine) Frame(time.Time) (media.Picture, bool, bool) {
	if !e.loaded {
		e.loaded = true
		e.command("loadfile", e.url, "replace", "0", "start="+mpvSeconds(e.startAt))
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	// A GPU write can precede mpv's initial seek and decoder restart. Hold
	// the first picture until that restart completes.
	changed := e.started && !e.closed && e.stats.Rendered != e.shownSerial
	if changed {
		e.shown, e.shownSerial = e.latest, e.stats.Rendered
		if g := e.guest; g != nil {
			g.Handoff(g.now())
		}
	}
	if e.shown < 0 || e.closed {
		return media.Picture{}, false, false
	}
	f := &e.ring[e.shown]
	return media.Picture{Surface: f.surface, W: f.w, H: f.h, RGBA: func([]byte) []byte {
		// A raster fallback cannot qualify this native GPU-only fixture.
		// Returning nil leaves the picture unavailable on that renderer.
		e.mu.Lock()
		e.stats.RasterRequests++
		e.mu.Unlock()
		return nil
	}}, changed, true
}

func (e *mpvEngine) wakeRenderer() {
	select {
	case e.renderWake <- struct{}{}:
	default:
	}
}

func (e *mpvEngine) renderLoop() {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer close(e.stop) // destroy the libmpv client after freeing its renderer
	defer e.releaseRender()
	for {
		select {
		case <-e.stopRender:
			return
		case <-e.renderWake:
		}
		e.mu.Lock()
		w, h := e.width, e.height
		stop := e.closed || e.err != nil
		i := (e.latest + 1) % len(e.ring)
		if i == e.shown {
			i = (i + 1) % len(e.ring)
		}
		e.mu.Unlock()
		if stop || w < 1 || h < 1 || w > 16384 || h > 16384 {
			continue
		}
		// Keep the current picture and the latest unpublished one available
		// while the worker draws into the third texture.
		updated := mpvCall(e.api.renderUpdate, e.render)&mpvRenderUpdateFrame != 0
		e.drawPending = e.drawPending || updated
		if e.drawPending {
			e.draw(i, w, h)
		}
	}
}

func (e *mpvEngine) draw(i, w, h int) {
	f := &e.ring[i]
	if f.tex == 0 || f.w != w || f.h != h {
		e.releaseSlot(f)
		if !f.allocate(e.dev, w, h) {
			e.fail(errors.New("libmpv: D3D11 の共有映像テクスチャを作成できません"))
			return
		}
		if e.gpuFixture {
			e.consumer.Watch(f.surface.NativeID)
		}
	}
	switch status := call(f.mutex, keyedAcquireSync, 0, 0); status {
	case 0x102: // WAIT_TIMEOUT: the compositor still holds the texture.
		time.AfterFunc(time.Millisecond, e.wakeRenderer)
		return
	case 0:
	default:
		e.fail(fmt.Errorf("libmpv: 共有テクスチャの取得に失敗しました (0x%08X)", uint32(status)))
		return
	}
	var startedAfterSeek bool
	if e.gpuFixture {
		e.mu.Lock()
		startedAfterSeek = e.stats.GPU.SeekIssued
		e.mu.Unlock()
	}
	var offer uint64
	var offerKnown bool
	if e.guest != nil {
		offer, offerKnown = e.guestFrameOffer()
	}
	status := e.renderTarget(f.tex)
	phase := -1
	if status >= 0 && e.guest == nil {
		if e.epochFixture {
			phase = e.probeEpoch(f)
		} else {
			e.probeFixtureMarker(f, startedAfterSeek)
		}
	}
	syncStatus := call(f.mutex, keyedReleaseSync, 0)
	if err := mpvCheck("render", status); err != nil {
		e.fail(err)
		return
	}
	if syncStatus != 0 {
		e.fail(fmt.Errorf("libmpv: 共有テクスチャの解放に失敗しました (0x%08X)", uint32(syncStatus)))
		return
	}
	e.drawPending = false
	e.mu.Lock()
	e.latest = i
	e.stats.Rendered++
	if g := e.guest; g != nil {
		g.Write(g.now(), offer, offerKnown, e.decode.Class())
	}
	if phase >= 0 && e.started {
		p := &e.stats.Epochs.Phases[phase]
		if !p.Seen {
			p.Seen = true
			p.WallMS = time.Since(e.epochStart).Milliseconds()
			p.PositionKnown, p.PositionMS = e.positionKnown, e.stats.Position.Milliseconds()
		}
		if p.Decode.Class() == "unknown" && e.decode.Class() != "unknown" {
			p.Decode = e.decode
		}
	}
	if e.gpuFixture && !e.epochFixture && e.guest == nil && e.started {
		// Sample only after a verified marker and a released GPU write in
		// the corresponding playback phase. Missing property evidence
		// leaves decode unknown independently of the picture check.
		p := &e.stats.GPU
		if !p.SeekIssued && p.Maroon && p.BeforeSeek.Class() == "unknown" {
			p.BeforeSeek = e.decode
		}
		if p.SeekConfirmed && p.MaroonAfterSeek && p.AfterSeek.Class() == "unknown" {
			p.AfterSeek = e.decode
		}
	}
	e.stats.Width, e.stats.Height = w, h
	e.mu.Unlock()
	e.wakeView()
}

func (e *mpvEngine) Interval() time.Duration { return 0 }

func (e *mpvEngine) State() (media.State, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	switch {
	case e.err != nil:
		return media.Failed, e.err
	case e.closed || e.eof && !e.seekPending:
		return media.Ended, nil
	case e.shown < 0:
		return media.Loading, nil
	case e.buffering:
		return media.Buffering, nil
	default:
		return media.Ready, nil
	}
}

func (e *mpvEngine) Size() (int, int) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.shown < 0 || e.closed {
		return 0, 0
	}
	f := &e.ring[e.shown]
	return f.w, f.h
}

func (e *mpvEngine) Duration() time.Duration {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.duration
}

func (e *mpvEngine) Position() time.Duration {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.stats.Position
}

func (e *mpvEngine) ConfirmedPosition() (time.Duration, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.stats.Position, e.positionKnown && !e.seeking && !e.seekPending && e.err == nil
}

func (e *mpvEngine) diagnostics() D3D11MPVStats {
	e.mu.Lock()
	defer e.mu.Unlock()
	s := e.stats
	s.GPU.LastObserved = e.lastAvailable
	if e.gpuFixture {
		s.GPU.Consumer, s.GPU.ConsumerConflict = e.consumer.Snapshot()
	}
	return s
}

func (e *mpvEngine) terminalSnapshot() MPVTerminal {
	e.mu.Lock()
	defer e.mu.Unlock()
	s := e.terminal
	s.EOF, s.DurationMS = e.eof, e.duration.Milliseconds()
	s.PositionKnown, s.PositionMS = e.positionKnown, e.stats.Position.Milliseconds()
	s.Seeking, s.SeekPending, s.Closed, s.EngineError = e.seeking, e.seekPending, e.closed, e.err != nil
	return s
}

func (e *mpvEngine) Play()  { e.command("set", "pause", "no") }
func (e *mpvEngine) Pause() { e.command("set", "pause", "yes") }

func (e *mpvEngine) Seek(d time.Duration) {
	e.mu.Lock()
	e.seekAt, e.seekPending, e.restarted = d, true, false
	if e.gpuFixture {
		e.stats.GPU.SeekIssued = true
		e.seekWrites = e.stats.Rendered
	}
	e.mu.Unlock()
	e.command("seek", mpvSeconds(d), "absolute+exact")
}

func (e *mpvEngine) SetLoop(on bool)      { e.command("set", "loop-file", mpvBool(on)) }
func (e *mpvEngine) SetRate(rate float64) { e.command("set", "speed", mpvNumber(rate)) }
func (e *mpvEngine) SetVolume(v float64)  { e.command("set", "volume", mpvNumber(100*v)) }
func (e *mpvEngine) SetMuted(on bool)     { e.command("set", "mute", mpvBool(on)) }
func mpvSeconds(d time.Duration) string   { return mpvNumber(d.Seconds()) }
func mpvNumber(v float64) string          { return strconv.FormatFloat(v, 'f', -1, 64) }
func mpvDuration(v float64) time.Duration { return time.Duration(v * float64(time.Second)) }

func mpvBool(on bool) string {
	if on {
		return "yes"
	}
	return "no"
}

func (e *mpvEngine) fail(err error) {
	e.mu.Lock()
	if e.err == nil && !e.closed {
		e.err = err
	}
	e.mu.Unlock()
	e.wakeView()
}

func (e *mpvEngine) Close() error {
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return nil
	}
	if g := e.guest; g != nil {
		g.First(&g.Data.Close, g.now())
	}
	e.closed, e.wake = true, nil
	e.mu.Unlock()
	e.Pause()
	e.handle = 0
	close(e.stopRender)
	return nil
}

func (e *mpvEngine) releaseRender() {
	if e.render != 0 {
		mpvCall(e.api.renderWakeup, e.render, 0, 0)
		mpvCall(e.api.renderFree, e.render)
		e.render = 0
	}
	for i := range e.ring {
		e.releaseSlot(&e.ring[i])
	}
	free(&e.ctx)
	free(&e.dev)
	if e.lease != nil {
		e.lease.Release()
	}
}

func (e *mpvEngine) releaseSlot(f *sharedFrame) {
	if e.gpuFixture && f.surface != nil {
		device.ForgetMPVSurface(f.surface.NativeID)
	}
	f.release()
}

func (e *mpvEngine) readEvents(handle uintptr) {
	defer close(e.done)
	defer syscall.FreeLibrary(e.api.dll)
	defer mpvClients.Delete(e.id)
	defer mpvCall(e.api.terminate, handle)
	defer mpvCall(e.api.wakeup, handle, 0, 0)
	var cacheTick <-chan time.Time
	if e.guest != nil && e.api.getPropertyAsync != 0 {
		t := time.NewTicker(time.Second)
		defer t.Stop()
		cacheTick = t.C
	}
	for {
		select {
		case <-e.stop:
			return
		case <-e.clientWake:
		case <-cacheTick:
			e.requestGuestCache(handle)
		}
		wake := false
		for {
			select {
			case <-e.stop:
				return
			default:
			}
			// The timeout is a C double. Windows amd64 SyscallN passes the
			// second argument's bits in XMM1 as well as RDX.
			p := mpvCall(e.api.waitEvent, handle, 0)
			ev := (*mpvEvent)(cptr(p))
			if ev.id == mpvEventNone {
				break
			}
			wake = e.handleEvent(ev) || wake
		}
		if wake {
			e.wakeRenderer()
			e.wakeView()
		}
	}
}

func (e *mpvEngine) handleEvent(ev *mpvEvent) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	switch ev.id {
	case mpvEventPlaybackRestart:
		if g := e.guest; g != nil {
			g.First(&g.Data.FirstRestart, g.now())
		}
		e.started, e.restarted = true, true
		e.confirmSeek()
		return true
	case mpvEventPropertyChange:
		return e.property(ev.userdata, (*mpvEventProperty)(ev.data))
	case mpvEventGetPropertyReply:
		e.readGuestCache(ev)
		return false
	case mpvEventEndFile:
		end := (*mpvEndFile)(ev.data)
		if end == nil {
			e.terminal.endFile(false, 0, 0)
		} else {
			e.terminal.endFile(true, end.reason, end.status)
		}
		if g := e.guest; g != nil {
			now := g.now()
			if !g.Data.FirstEndFile.Known {
				g.First(&g.Data.FirstEndFile, now)
				m := g.Data.Now
				m.WallMS = now
				g.Data.AtEndFile = &m
				if end != nil {
					g.Data.FirstEndReason, g.Data.FirstEndError = new(end.reason), new(end.status)
				}
			}
			g.Data.EndEvents++
			g.Data.AnyUncleanEnd = g.Data.AnyUncleanEnd || end == nil || end.reason != 0 || end.status != 0
			g.Data.EndReason, g.Data.EndError = nil, nil
			if end != nil {
				g.Data.EndReason, g.Data.EndError = new(end.reason), new(end.status)
			}
		}
		if end != nil && end.reason == mpvEndFileError {
			e.err = fmt.Errorf("libmpv: 再生エラー (%d)", end.status)
			return true
		}
		if e.guest != nil {
			return true
		}
	case mpvEventCommandReply:
		if ev.status < 0 {
			e.err = mpvCheck("command", ev.status)
			return true
		}
	case mpvEventQueueOverflow, mpvEventShutdown:
		if e.guest != nil && ev.id == mpvEventQueueOverflow {
			e.guest.Data.QueueLost = true
		}
		e.err = fmt.Errorf("libmpv: イベント処理が終了しました (%d)", ev.id)
		return true
	}
	return false
}

func (e *mpvEngine) confirmSeek() bool {
	if e.seekPending && e.restarted && !e.seeking && e.positionKnown &&
		(math.Abs((e.stats.Position-e.seekAt).Seconds()) <= 0.5 || e.eof && e.seekAt >= e.duration) {
		e.seekPending = false
		if e.gpuFixture && e.stats.GPU.SeekIssued {
			e.stats.GPU.SeekConfirmed = true
			e.stats.GPU.SeekConfirmedMS = e.stats.Position.Milliseconds()
		}
		return true
	}
	return false
}
