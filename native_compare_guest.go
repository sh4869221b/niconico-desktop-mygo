//go:build mygo_compare_native_ui && mygo_mf_stall_observer && !mygo_mf_stall_fixture

package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/mfstall"
	"github.com/egoist/mygo/ui"
	"github.com/sh4869221b/niconico-desktop-mygo/internal/nicourl"
)

const guestWarmup, guestLimit, guestWatchdog = mfstall.WarmStart, mfstall.WarmEnd, 16 * time.Minute

type nativeGuestOptions struct {
	target, dir string
}

func parseNativeGuestOptions(args []string, enabled bool) (nativeGuestOptions, error) {
	const playFlag, dirFlag = "--diagnostic-guest-play", "--diagnostic-run-dir"
	if !slices.Contains(args, playFlag) && !slices.Contains(args, dirFlag) {
		return nativeGuestOptions{}, nil
	}
	if !enabled {
		return nativeGuestOptions{}, errors.New("guest playback requires the Windows MF observer build and MYGO_COMPARE_NATIVE_UI=1")
	}
	const usage = "usage: --diagnostic-guest-play <sm22327294|sm22519437> --diagnostic-run-dir <new absolute directory>"
	if len(args) != 4 || args[0] != playFlag ||
		args[2] != dirFlag || !filepath.IsAbs(args[3]) || runtime.GOOS == "windows" && len(filepath.VolumeName(args[3])) != 2 {
		return nativeGuestOptions{}, errors.New(usage)
	}
	switch id := strings.ToLower(args[1]); id {
	case "sm22327294", "sm22519437":
		return nativeGuestOptions{nicourl.ExpandShortPath(id), filepath.Clean(args[3])}, nil
	default:
		return nativeGuestOptions{}, errors.New(usage)
	}
}

type nativeGuestReceipt struct {
	Schema       string `json:"schema"`
	Stage        string `json:"stage"`
	Backend      string `json:"backend"`
	ElapsedMS    int64  `json:"run_elapsed_ms"`
	PositionMS   *int64 `json:"confirmed_app_position_ms,omitempty"`
	VideoSize    [2]int `json:"video_size_px"`
	Reason       string `json:"reason,omitempty"`
	CleanAppExit bool   `json:"clean_app_exit,omitempty"`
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
	ready, warmup                           bool
	player                                  *playerWindow
	attempt                                 *nativePlayer
	lastPositionMS                          int64
	positionObserved                        bool
	videoSize                               [2]int
	reason                                  string
	write                                   func(string, any)
	quit                                    func()
	records                                 chan nativeGuestWrite
	writesFinished                          chan error
	probe                                   *mfstall.Recorder
	presentContext                          bool
	effects                                 guestEffects
}

func (b *browser) configureNativeGuest(args []string) error {
	opts, err := parseNativeGuestOptions(args, b.nativeComparisonUI)
	if err != nil || opts.target == "" {
		return err
	}
	if hasNativePlaybackOverride() {
		return errors.New("guest run requires its own receipt directory and the normal GUI launch")
	}
	presentContext, err := parseNativeGuestContext(os.Getenv("MYGO_MF_STALL_CONTEXT"))
	if err != nil {
		return err
	}
	if err := createNativeGuestProfile(opts.dir); err != nil {
		return err
	}
	g := &nativeGuestRun{dir: opts.dir, target: opts.target, backend: "mf", launched: time.Now(), quit: mygo.App.Quit,
		records: make(chan nativeGuestWrite, 4), writesFinished: make(chan error, 1), presentContext: presentContext}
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
	return nil
}

func hasNativePlaybackOverride() bool {
	return os.Getenv("MYGO_COMPARE_NATIVE_GEOMETRY") != "" || os.Getenv("MYGO_GENERATE") != "" ||
		os.Getenv("MYGO_UNCAPPED") != "" || os.Getenv("MYGO_NATIVE_BACKEND") != ""
}

func parseNativeGuestContext(value string) (bool, error) {
	switch value {
	case "":
		return false, nil
	case "1":
		return true, nil
	default:
		return false, errors.New("MYGO_MF_STALL_CONTEXT must be unset or 1")
	}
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
		writeNewComparisonJSON(filepath.Join(profile, "native-audio.json"), nativeAudioPreferences{Volume: defaultNativeVolume}) != nil ||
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
		g.playDetail(route, b.busy, b.resultErr, b.playMode, func(target string) {
			if g.presentContext {
				g.probe = mfstall.StartGuestFlight()
			} else {
				g.probe = mfstall.StartGuest()
			}
			if g.probe == nil {
				g.stop("observer-unavailable")
				return
			}
			b.openPlayer(target)
		})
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

func (b *browser) observeNativeGuestPlayback(p *playerWindow, n *nativePlayer, c *ui.Context, position time.Duration, confirmed bool) {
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
		g.stop("ended-before-limit")
		return
	}
	if g.probe != nil {
		g.probe.ObservePlayback(position, confirmed, s.Buffering())
	}
	if s.Ready() && !s.Preparing() {
		w, h := s.Size()
		if (g.warmup || confirmed && position >= guestWarmup) && (!confirmed || position < guestLimit) {
			g.effects.observe(c, n)
		}
		g.observePosition(position, confirmed, [2]int{w, h})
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
	return nativeGuestReceipt{Schema: "mygo-mf-guest-long-v2", Stage: stage, Backend: g.backend,
		ElapsedMS: time.Since(g.launched).Milliseconds(), PositionMS: position, VideoSize: g.videoSize}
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
	if g.probe != nil {
		report := g.probe.FinishGuest()
		g.write("stall.json", buildMFGuestReport(report, g.effects, g.videoSize, g.reason, runErr == nil))
	}
	close(g.records)
	writeErr := <-g.writesFinished
	result := g.receipt("app-run-returned")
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

func writeNewComparisonJSON(path string, receipt any) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	err = json.NewEncoder(f).Encode(receipt)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	return err
}
