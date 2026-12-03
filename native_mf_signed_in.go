//go:build mygo_compare_native_ui && mygo_mf_stall_observer && !mygo_mf_stall_fixture

package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/mfstall"
	"github.com/egoist/mygo/ui"
)

type nativeSignedInRun struct {
	output   *os.File
	done     chan error
	watchdog *time.Timer
	probe    *mfstall.Recorder
	player   *playerWindow
	attempt  *nativePlayer
	effects  guestEffects
	size     [2]int
	reason   string
	saving   bool
	launch   signedInLaunch
}

func (b *browser) configureNativeSignedIn(args []string) error {
	target, err := parseNativeSignedInPlay(args)
	if err != nil {
		return err
	}
	path := os.Getenv("MYGO_MF_SIGNED_IN_REPORT")
	if path == "" {
		if target != "" {
			return errors.New("signed-in diagnostic Play requires MYGO_MF_SIGNED_IN_REPORT")
		}
		return nil
	}
	opts, err := parseNativeGuestOptions(args, b.nativeComparisonUI)
	if !b.nativeComparisonUI || err != nil || opts.target != "" || hasNativePlaybackOverride() {
		return errors.New("signed-in MF measurement requires a normal launch of the Windows observer build with MYGO_COMPARE_NATIVE_UI=1")
	}
	if !filepath.IsAbs(path) || runtime.GOOS == "windows" && len(filepath.VolumeName(path)) != 2 {
		return errors.New("signed-in MF report requires a new absolute local file path")
	}
	output, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return errors.New("could not reserve the signed-in MF report")
	}
	b.nativeSignedIn = &nativeSignedInRun{output: output, done: make(chan error, 1), launch: signedInLaunch{target: target}}
	return nil
}

// Called on the normal quality-selection path before a new engine opens.
// The first High attempt is the only one measured in this process.
func (b *browser) startNativeSignedInAttempt(p *playerWindow, n *nativePlayer) {
	g := b.nativeSignedIn
	if g == nil || g.reason != "" {
		return
	}
	if g.attempt != nil {
		g.end("player-or-quality-changed")
		return
	}
	if n.quality != qualityHigh {
		return
	}
	if g.launch.target != "" && (!g.launch.highGranted || p.target != g.launch.target) {
		g.end("different-play-started")
		return
	}
	if b.loginState != loginAuthenticated {
		g.end("login-not-confirmed")
		return
	}
	if p != b.player || p.mode != nativePlayback || p.native != n {
		g.end("player-or-quality-changed")
		return
	}
	if n.startAt >= guestWarmup {
		g.end("started-after-lead-in")
		return
	}
	// The recorder scopes events to one MF engine and one renderer. It does
	// not read application account state or change how playback is opened.
	g.probe = mfstall.StartGuestFlight()
	if g.probe == nil {
		g.end("observer-unavailable")
		return
	}
	g.player, g.attempt = p, n
	if g.watchdog != nil {
		g.watchdog.Stop()
	}
	g.watchdog = time.AfterFunc(guestWatchdog, func() {
		mygo.RunOnMain(func() { g.end("watchdog-timeout") })
	})
}

func (b *browser) observeNativeSignedInPlayback(p *playerWindow, n *nativePlayer, c *ui.Context, duration, position time.Duration, confirmed bool) {
	g := b.nativeSignedIn
	if g == nil || g.probe == nil || g.reason != "" {
		return
	}
	if b.player != p || g.player != p || g.attempt != n || p.mode != nativePlayback || n.quality != qualityHigh {
		g.endAfterView("player-or-quality-changed")
		return
	}
	if b.loginState == loginGuest {
		g.endAfterView("login-ended")
		return
	}
	s := n.stream
	if s == nil {
		if !n.loadingStream {
			g.endAfterView("playback-failed")
		}
		return
	}
	if s.Ended() && (!confirmed || position < guestLimit) {
		g.endAfterView("ended-before-limit")
		return
	}
	if !s.Ready() || s.Preparing() {
		return
	}
	w, h := s.Size()
	if w <= 0 || h <= 0 {
		return
	}
	if reason := g.checkVideo([2]int{w, h}, duration); reason != "" {
		g.endAfterView(reason)
		return
	}
	buffering := s.Buffering()
	g.probe.ObservePlayback(position, confirmed, buffering)
	if confirmed && position >= guestLimit {
		g.endAfterView("app-position-at-12m")
		return
	}
	if g.effects.Samples != 0 || confirmed && position >= guestWarmup {
		g.effects.observe(c, n)
	}
}

func (g *nativeSignedInRun) checkVideo(size [2]int, duration time.Duration) string {
	if g.size != [2]int{} && g.size != size {
		return "video-size-changed"
	}
	g.size = size
	if size != [2]int{1920, 1080} {
		return "video-is-not-1080p"
	}
	if duration > 0 && duration < guestLimit {
		return "video-shorter-than-12m"
	}
	return ""
}

// Let the current View hook finish before taking the final snapshot.
func (g *nativeSignedInRun) endAfterView(reason string) {
	g.reason = reason
	go mygo.RunOnMain(g.save)
}

func (b *browser) closeNativeSignedInPlayer(p *playerWindow) {
	if g := b.nativeSignedIn; g != nil && g.player == p {
		g.end("player-closed")
	}
}

func (g *nativeSignedInRun) end(reason string) {
	if g.reason == "" {
		g.reason = reason
	}
	g.save()
}

type nativeSignedInReport struct {
	mfGuestReport
	Termination string `json:"termination"`
}

func (g *nativeSignedInRun) save() {
	if g.saving {
		return
	}
	g.saving = true
	if g.watchdog != nil {
		g.watchdog.Stop()
	}
	var measurement mfstall.GuestReport
	if g.probe != nil {
		measurement = g.probe.FinishGuest()
		g.probe = nil
	}
	report := buildMFPlaybackReport(measurement, g.effects, g.size, [2]int{1920, 1080}, g.reason, true)
	report.Schema = "mygo-mf-signed-in-1080p-v1"
	receipt := nativeSignedInReport{report, g.reason}
	// The reserved file contains one anonymous report. No writes run in a
	// view, renderer or MF callback.
	go func() {
		err := json.NewEncoder(g.output).Encode(receipt)
		if closeErr := g.output.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			err = errors.New("could not write the signed-in MF report")
		}
		g.done <- err
	}()
}

func (b *browser) finishNativeSignedIn() error {
	if g := b.nativeSignedIn; g != nil {
		b.nativeSignedIn = nil
		g.end("app-closed-before-limit")
		return <-g.done
	}
	return nil
}
