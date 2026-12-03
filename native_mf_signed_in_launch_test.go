//go:build mygo_compare_native_ui && mygo_mf_stall_observer && !mygo_mf_stall_fixture

package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestNativeSignedInPlayRequiresAnExplicitCandidateAndReport(t *testing.T) {
	target := home + "watch/so41178183"
	valid := []string{signedInPlayFlag, signedInPlayID}
	for _, args := range [][]string{
		{signedInPlayFlag}, {signedInPlayFlag + "=" + signedInPlayID},
		{signedInPlayFlag, "so42904900"}, {signedInPlayFlag, target},
		{signedInPlayFlag, signedInPlayID + "?from=1"},
		{signedInPlayFlag, signedInPlayID, "--diagnostic-guest-play", "sm22327294"},
	} {
		if got, err := parseNativeSignedInPlay(args); err == nil || got != "" {
			t.Fatalf("unexpectedly accepted %v", args)
		}
	}
	if got, err := parseNativeSignedInPlay(valid); err != nil || got != target {
		t.Fatalf("wrong candidate: %q, %v", got, err)
	}
	if got, err := parseNativeSignedInPlay([]string{target}); got != "" || err != nil {
		t.Fatal("ordinary use of a video URL opted in to Play")
	}
	for _, name := range []string{"MYGO_MF_SIGNED_IN_REPORT", "MYGO_NATIVE_BACKEND", "MYGO_GENERATE", "MYGO_COMPARE_NATIVE_GEOMETRY", "MYGO_UNCAPPED"} {
		t.Setenv(name, "")
	}
	b := &browser{nativeComparisonUI: true}
	if err := b.configureNativeSignedIn(valid); err == nil || b.nativeSignedIn != nil {
		t.Fatal("startup Play was accepted without an explicit report")
	}
	path := filepath.Join(t.TempDir(), "receipt.json")
	t.Setenv("MYGO_MF_SIGNED_IN_REPORT", path)
	if err := (&browser{}).configureNativeSignedIn(valid); err == nil {
		t.Fatal("startup Play was accepted without explicit comparison mode")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("rejected launch created a report")
	}
	if err := b.configureNativeSignedIn(valid); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = b.finishNativeSignedIn() })
	if b.nativeSignedInInitialTarget(home) != target || b.nativeSignedIn.launch.request != 0 || b.nativeGuest != nil {
		t.Fatal("startup did not select only the normal signed-in detail route")
	}
}

func TestNativeSignedInPlayDispatchesTheNormalRequestExactlyOnce(t *testing.T) {
	target := home + "watch/so41178183"
	route := routeFor(target)
	b, path := newSignedInLaunchTest(t, target)
	g := b.nativeSignedIn
	g.launch.ready = false
	// The normal handler enqueues a UI request. No window or media engine
	// can be opened in this test.
	b.librarySessionEnding, b.epoch = true, 12
	b.playNativeSignedInDetail(route)
	g.launch.ready = true
	b.loginBusy = true
	b.playNativeSignedInDetail(route)
	b.loginBusy, b.busy = false, true
	b.playNativeSignedInDetail(route)
	b.busy = false
	b.playNativeSignedInDetail(routeFor(home + "watch/so42904900"))
	if b.playbackRequest != 0 || g.launch.request != 0 {
		t.Fatal("unready or unrelated detail dispatched Play")
	}
	b.playNativeSignedInDetail(route)
	b.playNativeSignedInDetail(route)
	if b.playbackRequest != 1 || g.launch.request != 1 {
		t.Fatal("normal Play was not dispatched exactly once")
	}
	if quality, ok := b.nativeSignedInLaunchQuality(2, route, nativePlayback); !ok || quality != qualityAuto {
		t.Fatal("a different Play request got the diagnostic quality")
	}
	if quality, ok := b.nativeSignedInLaunchQuality(1, route, nativePlayback); !ok || quality != qualityHigh {
		t.Fatal("the matching queued request did not select the ordinary High mode")
	}
	if _, ok := b.nativeSignedInLaunchQuality(1, route, nativePlayback); ok {
		t.Fatal("the diagnostic Play request could be repeated")
	}
	p := &playerWindow{mode: nativePlayback, target: route.target, native: &nativePlayer{quality: qualityHigh}}
	b.player = p
	b.startNativeSignedInAttempt(p, p.native)
	if g.probe == nil || g.attempt != p.native || g.player != p {
		t.Fatal("the selected High attempt did not enter the existing 1080p observer")
	}
	b.closeNativeSignedInPlayer(p)
	if err := b.finishNativeSignedIn(); err != nil {
		t.Fatal(err)
	}
	verifyNativeSignedInReport(t, path, "player-closed")
}

func TestNativeSignedInPlayStopsWhenOrdinaryPreconditionsFail(t *testing.T) {
	target := home + "watch/so41178183"
	route := routeFor(target)
	for _, scenario := range []struct {
		name    string
		reason  string
		prepare func(*browser)
	}{
		{"guest", "login-not-confirmed", func(b *browser) { b.loginState = loginGuest }},
		{"failed detail", "public-detail-unavailable", func(b *browser) { b.resultErr = errors.New("detail unavailable") }},
		{"web mode", "native-playback-not-selected", func(b *browser) { b.playMode = webPlayback }},
		{"blocked settings", "native-playback-not-selected", func(b *browser) { b.playbackBlocked = true }},
		{"different player", "different-play-started", func(b *browser) { b.player = &playerWindow{} }},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			b, path := newSignedInLaunchTest(t, target)
			scenario.prepare(b)
			b.playNativeSignedInDetail(route)
			if b.playbackRequest != 0 {
				t.Fatal("rejected launch dispatched Play")
			}
			if err := b.finishNativeSignedIn(); err != nil {
				t.Fatal(err)
			}
			verifyNativeSignedInReport(t, path, scenario.reason)
		})
	}
}

func TestNativeSignedInPlayRechecksTheQueuedRequest(t *testing.T) {
	target := home + "watch/so41178183"
	route := routeFor(target)
	for _, scenario := range []struct {
		name   string
		reason string
		change func(*browser)
	}{
		{"logged out", "login-not-confirmed", func(b *browser) { b.loginState = loginGuest }},
		{"navigated", "startup-play-cancelled", func(b *browser) { b.epoch++ }},
		{"superseded", "startup-play-cancelled", func(b *browser) { b.playbackRequest++ }},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			b, path := newSignedInLaunchTest(t, target)
			b.playbackRequest = 1
			b.nativeSignedIn.launch.request, b.nativeSignedIn.launch.epoch = 1, b.epoch
			scenario.change(b)
			if quality, ok := b.nativeSignedInLaunchQuality(1, route, nativePlayback); ok || quality != qualityAuto {
				t.Fatal("obsolete request could still play in High")
			}
			if err := b.finishNativeSignedIn(); err != nil {
				t.Fatal(err)
			}
			verifyNativeSignedInReport(t, path, scenario.reason)
		})
	}
}

func newSignedInLaunchTest(t *testing.T, target string) (*browser, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "receipt.json")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	g := &nativeSignedInRun{launch: signedInLaunch{target: target, ready: true}, output: f, done: make(chan error, 1)}
	b := &browser{nativeSignedIn: g, playMode: nativePlayback, loginState: loginAuthenticated}
	t.Cleanup(func() { _ = b.finishNativeSignedIn() })
	return b, path
}
