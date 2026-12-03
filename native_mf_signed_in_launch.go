//go:build mygo_compare_native_ui && mygo_mf_stall_observer && !mygo_mf_stall_fixture

package main

import (
	"errors"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/sh4869221b/niconico-desktop-mygo/internal/nicourl"
)

const signedInPlayFlag = "--diagnostic-signed-in-play"
const signedInPlayID = "so41178183"
const signedInLaunchTimeout = 45 * time.Second

type signedInLaunch struct {
	target      string
	ready       bool
	request     uint64
	epoch       uint64
	highGranted bool
}

func parseNativeSignedInPlay(args []string) (string, error) {
	for _, arg := range args {
		if arg == signedInPlayFlag || strings.HasPrefix(arg, signedInPlayFlag+"=") {
			if len(args) != 2 || args[0] != signedInPlayFlag || args[1] != signedInPlayID {
				return "", errors.New("usage: --diagnostic-signed-in-play so41178183")
			}
			return nicourl.ExpandShortPath(signedInPlayID), nil
		}
	}
	return "", nil
}

func (b *browser) nativeSignedInInitialTarget(target string) string {
	if g := b.nativeSignedIn; g != nil && g.launch.target != "" {
		return g.launch.target
	}
	return target
}

func (b *browser) waitForNativeSignedInGUI() {
	g := b.nativeSignedIn
	if g == nil || g.launch.target == "" {
		return
	}
	b.win.OnReadyToShow(func() {
		g.launch.ready = true
		b.win.Invalidate()
	})
	g.watchdog = time.AfterFunc(signedInLaunchTimeout, func() {
		mygo.RunOnMain(func() {
			if g.attempt == nil && g.reason == "" {
				g.end("startup-play-timeout")
			}
		})
	})
}

func (b *browser) playNativeSignedInDetail(route screenRoute) {
	g := b.nativeSignedIn
	if g == nil || g.launch.target == "" || !g.launch.ready || g.launch.request != 0 ||
		g.reason != "" || b.closed || b.busy || b.loginBusy ||
		route.kind != screenVideo || route.target != g.launch.target {
		return
	}
	switch {
	case b.resultErr != nil:
		g.end("public-detail-unavailable")
	case b.loginState != loginAuthenticated:
		g.end("login-not-confirmed")
	case b.playMode != nativePlayback || b.playbackBlocked:
		g.end("native-playback-not-selected")
	case b.player != nil:
		g.end("different-play-started")
	default:
		g.launch.request, g.launch.epoch = b.playbackRequest+1, b.epoch
		// Same entry point, request queue and visible window as the Play button.
		b.openPlayer(route.target)
	}
}

func (b *browser) nativeSignedInLaunchQuality(request uint64, route screenRoute, mode playbackMode) (streamQuality, bool) {
	g := b.nativeSignedIn
	if g == nil || g.launch.request == 0 || request != g.launch.request {
		return qualityAuto, true
	}
	if g.reason != "" || g.launch.highGranted {
		return qualityAuto, false
	}
	switch {
	case b.closed || b.playbackRequest != request || b.epoch != g.launch.epoch ||
		route.target != g.launch.target || b.player != nil:
		g.end("startup-play-cancelled")
	case b.loginBusy || b.loginState != loginAuthenticated:
		g.end("login-not-confirmed")
	case mode != nativePlayback || b.playMode != nativePlayback || b.playbackBlocked:
		g.end("native-playback-not-selected")
	default:
		g.launch.highGranted = true
		return qualityHigh, true
	}
	return qualityAuto, false
}
