//go:build mygo_compare_native_ui

package main

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"time"

	"github.com/egoist/mygo"
	"github.com/sh4869221b/niconico-desktop-mygo/internal/nicourl"
)

const guestWarmup, guestLimit, guestWatchdog = 2 * time.Minute, 12 * time.Minute, 15 * time.Minute

type nativeGuestOptions struct {
	target, dir  string
	autoGeometry bool
}

func parseNativeGuestOptions(args []string, enabled bool) (nativeGuestOptions, error) {
	const playFlag, dirFlag, autoFlag = "--diagnostic-guest-play", "--diagnostic-run-dir", "--diagnostic-auto-geometry"
	if !slices.Contains(args, playFlag) && !slices.Contains(args, dirFlag) && !slices.Contains(args, autoFlag) {
		return nativeGuestOptions{}, nil
	}
	if !enabled {
		return nativeGuestOptions{}, errors.New("guest playback requires the Windows comparison build and MYGO_COMPARE_NATIVE_UI=1")
	}
	auto := len(args) == 5 && args[4] == autoFlag
	if (len(args) != 4 && !auto) || args[0] != playFlag || len(args[1]) > 18 || !nicourl.IsVideoID(args[1]) ||
		args[2] != dirFlag || !filepath.IsAbs(args[3]) || runtime.GOOS == "windows" && len(filepath.VolumeName(args[3])) != 2 {
		return nativeGuestOptions{}, errors.New("usage: --diagnostic-guest-play <public video ID> --diagnostic-run-dir <new absolute directory> [--diagnostic-auto-geometry]")
	}
	return nativeGuestOptions{nicourl.ExpandShortPath(args[1]), filepath.Clean(args[3]), auto}, nil
}

type nativeGuestReceipt struct {
	Schema        string               `json:"schema"`
	Stage         string               `json:"stage"`
	Backend       string               `json:"backend"`
	ElapsedMS     int64                `json:"run_elapsed_ms"`
	PositionMS    *int64               `json:"confirmed_app_position_ms,omitempty"`
	VideoSize     [2]int               `json:"video_size_px"`
	Reason        string               `json:"reason,omitempty"`
	GeometryReady bool                 `json:"geometry_settled,omitempty"`
	CleanAppExit  bool                 `json:"clean_app_exit,omitempty"`
	Terminal      *nativeGuestTerminal `json:"terminal_evidence,omitempty"`
}

type nativeGuestWrite struct {
	name  string
	value any
}

type nativeGuestRun struct {
	dir, target, backend                    string
	launched                                time.Time
	watchdog                                *time.Timer
	setup, guiReady, navigating, dispatched bool
	ready, warmup, geometryReady            bool
	player                                  *playerWindow
	attempt                                 *nativePlayer
	lastPositionMS                          int64
	positionObserved                        bool
	videoSize                               [2]int
	reason                                  string
	captureTerminal                         bool
	terminal                                *nativeGuestTerminal
	write                                   func(string, any)
	quit                                    func()
	records                                 chan nativeGuestWrite
	writesFinished                          chan error
}

func (b *browser) configureNativeGuest(args []string) error {
	opts, err := parseNativeGuestOptions(args, b.nativeComparisonUI)
	if err != nil || opts.target == "" {
		return err
	}
	if os.Getenv("MYGO_COMPARE_NATIVE_GEOMETRY") != "" || os.Getenv("MYGO_GENERATE") != "" || os.Getenv("MYGO_UNCAPPED") != "" {
		return errors.New("guest run requires its own receipt directory and the normal GUI launch")
	}
	backend := "mf"
	switch os.Getenv("MYGO_NATIVE_BACKEND") {
	case "":
	case "libmpv-d3d11":
		backend = "libmpv-d3d11"
	default:
		return errors.New("unrecognized guest comparison backend")
	}
	if err := createNativeGuestProfile(opts.dir); err != nil {
		return err
	}
	g := &nativeGuestRun{dir: opts.dir, target: opts.target, backend: backend, launched: time.Now(), quit: mygo.App.Quit,
		records: make(chan nativeGuestWrite, 4), writesFinished: make(chan error, 1), captureTerminal: os.Getenv("MYGO_COMPARE_NATIVE_TERMINAL") == "1"}
	g.write = func(name string, value any) { g.records <- nativeGuestWrite{name, value} }
	go func() {
		var first error
		for record := range g.records {
			if err := writeNewComparisonJSON(filepath.Join(g.dir, record.name), record.value); err != nil && first == nil {
				first = err
			}
		}
		g.writesFinished <- first
	}()
	b.nativeGuest = g
	if opts.autoGeometry {
		b.nativeGeometry = &nativeGeometryProbe{auto: true, backend: backend, emit: func(receipt nativeGeometryReceipt) {
			g.geometryReady = receipt.VideoSettled && receipt.CommentsSettled
			g.write("geometry.json", receipt)
		}}
	}
	return nil
}

func createNativeGuestProfile(dir string) error {
	if err := os.Mkdir(dir, 0700); err != nil {
		return errors.New("guest run directory must be new and writable")
	}
	roaming, local := filepath.Join(dir, "roaming"), filepath.Join(dir, "local")
	profile := filepath.Join(roaming, "NiconicoDesktopMyGo")
	if os.MkdirAll(profile, 0700) != nil || os.Mkdir(local, 0700) != nil ||
		writeNewComparisonJSON(filepath.Join(profile, "playback.json"), map[string]string{"player": "native"}) != nil ||
		writeNewComparisonJSON(filepath.Join(profile, "native-display.json"), nativeDisplayPreferences{Danmaku: "show"}) != nil ||
		writeNewComparisonJSON(filepath.Join(profile, "history.json"), map[string]bool{"recordHistory": false}) != nil ||
		os.Setenv("APPDATA", roaming) != nil || os.Setenv("LOCALAPPDATA", local) != nil {
		return errors.New("could not prepare the isolated guest profile")
	}
	return nil
}

func (b *browser) waitForNativeGuestGUI() {
	if g := b.nativeGuest; g != nil {
		b.win.OnReadyToShow(func() {
			g.guiReady = true
			b.maybeOpenNativeGuestDetail()
		})
	}
}

func (b *browser) startNativeGuestGUI() {
	g := b.nativeGuest
	g.setup = true
	g.watchdog = time.AfterFunc(time.Until(g.launched.Add(guestWatchdog)), func() {
		mygo.RunOnMain(func() { g.stop("watchdog-timeout") })
	})
	b.maybeOpenNativeGuestDetail()
}

func (b *browser) maybeOpenNativeGuestDetail() {
	g := b.nativeGuest
	if !g.setup || !g.guiReady || g.navigating {
		return
	}
	g.navigating = true
	go mygo.RunOnMain(func() {
		if !b.closed && g.reason == "" {
			b.navigate(g.target)
		}
	})
}

func (b *browser) playNativeGuestDetail(route screenRoute) {
	if g := b.nativeGuest; g != nil && !b.closed {
		// This is the same method used by the detail view's Play button.
		g.playDetail(route, b.busy, b.resultErr, b.playMode, b.openPlayer)
	}
}

func (g *nativeGuestRun) playDetail(route screenRoute, busy bool, detailErr error, mode playbackMode, play func(string)) {
	if !g.navigating || g.dispatched || g.reason != "" || busy || route.kind != screenVideo || route.target != g.target {
		return
	}
	if detailErr != nil || mode != nativePlayback {
		g.stop("public-detail-unavailable")
		return
	}
	g.dispatched = true
	g.write("start.json", g.receipt("detail-play-dispatched"))
	play(route.target)
}

func (b *browser) observeNativeGuestPlayback(p *playerWindow, n *nativePlayer, position, duration time.Duration, confirmed bool) {
	g := b.nativeGuest
	if g == nil || !g.dispatched || g.reason != "" {
		return
	}
	if p.target != g.target || p.mode != nativePlayback || n.quality != qualityHigh ||
		g.attempt != nil && (g.player != p || g.attempt != n) {
		g.stop("player-changed")
		return
	}
	g.player, g.attempt = p, n
	if n.stream == nil {
		if !n.loadingStream {
			g.stop("playback-failed")
		}
		return
	}
	s := n.stream
	if s.Ended() && (!confirmed || position < guestLimit) {
		g.endBeforeLimit(n, position, duration, confirmed)
		return
	}
	if s.Ready() && !s.Preparing() {
		w, h := s.Size()
		alreadyWarm := g.warmup
		if confirmed && position >= guestLimit {
			g.capturePlaybackTerminal(n, "limit-observed", position, duration, true)
		}
		g.observePosition(position, confirmed, [2]int{w, h})
		if !alreadyWarm && g.warmup && b.nativeGeometry != nil {
			b.nativeGeometry.expireAuto()
		}
	}
}

func (g *nativeGuestRun) observePosition(position time.Duration, confirmed bool, size [2]int) {
	if g.reason != "" || size[0] <= 0 || size[1] <= 0 {
		return
	}
	if confirmed {
		g.lastPositionMS, g.positionObserved = position.Milliseconds(), true
	}
	if !g.ready {
		g.ready, g.videoSize = true, size
		g.write("ready.json", g.receipt("native-picture-ready"))
	} else if g.videoSize != size {
		g.stop("video-size-changed")
		return
	}
	if confirmed && position >= guestWarmup && !g.warmup {
		g.warmup = true
		g.write("warmup.json", g.receipt("app-position-at-2m"))
	}
	if confirmed && position >= guestLimit {
		g.stop("app-position-at-12m")
	}
}

func (g *nativeGuestRun) receipt(stage string) nativeGuestReceipt {
	var position *int64
	if g.positionObserved {
		position = new(g.lastPositionMS)
	}
	return nativeGuestReceipt{Schema: "mygo-native-guest-run-v1", Stage: stage, Backend: g.backend,
		ElapsedMS: time.Since(g.launched).Milliseconds(), PositionMS: position, VideoSize: g.videoSize,
		GeometryReady: g.geometryReady}
}

func (g *nativeGuestRun) stop(reason string) {
	if g.reason == "" {
		g.reason = reason
		g.quit()
	}
}

func (b *browser) finishNativeGuest(runErr error) error {
	g := b.nativeGuest
	if g == nil {
		return nil
	}
	if g.watchdog != nil {
		g.watchdog.Stop()
	}
	close(g.records)
	writeErr := <-g.writesFinished
	result := g.receipt("app-run-returned")
	g.terminal.captureAfterAppRun()
	result.Terminal = g.terminal
	result.CleanAppExit, result.Reason = runErr == nil, g.reason
	switch {
	case runErr != nil:
		result.Reason = "app-run-error"
	case writeErr != nil:
		result.Reason = "receipt-write-error"
	case result.Reason == "":
		result.Reason = "closed-before-limit"
	}
	if err := writeNewComparisonJSON(filepath.Join(g.dir, "termination.json"), result); err != nil || writeErr != nil {
		return errors.New("could not write complete guest comparison receipts")
	}
	return nil
}
