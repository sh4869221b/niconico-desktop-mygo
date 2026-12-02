//go:build mygo_compare_native_ui

package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui/video"
)

func TestNativeGuestArgumentsRequireModePublicIDAndNewRunPath(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "fresh")
	valid := []string{"--diagnostic-guest-play", "SM12345", "--diagnostic-run-dir", dir, "--diagnostic-auto-geometry"}
	got, err := parseNativeGuestOptions(valid, true)
	if err != nil || got.target != home+"watch/sm12345" || got.dir != dir || !got.autoGeometry {
		t.Fatalf("wrong run options: %+v %v", got, err)
	}
	if got, err := parseNativeGuestOptions(valid[:4], true); err != nil || got.autoGeometry {
		t.Fatal("geometry is automatic without its explicit option")
	}
	if got, err := parseNativeGuestOptions(valid, false); err == nil || got.target != "" {
		t.Fatal("startup was admitted without comparison mode")
	}
	for _, args := range [][]string{
		{"--diagnostic-auto-geometry"}, {"--diagnostic-guest-play"},
		{"--diagnostic-guest-play", "https://example.test/watch/sm12345", "--diagnostic-run-dir", dir},
		{"--diagnostic-guest-play", "sm12345?from=8", "--diagnostic-run-dir", dir},
		{"--diagnostic-guest-play", "sm12345/extra", "--diagnostic-run-dir", dir},
		{"--diagnostic-guest-play", "12345", "--diagnostic-run-dir", dir},
		{"--diagnostic-guest-play", "sm12345", "--diagnostic-run-dir", "relative"},
		append(append([]string{}, valid...), "--diagnostic-auto-geometry"),
	} {
		if got, err := parseNativeGuestOptions(args, true); err == nil || got.target != "" {
			t.Fatalf("unexpectedly admitted %q", args)
		}
	}
	if got, err := parseNativeGuestOptions([]string{home + "watch/sm12345"}, true); err != nil || got.target != "" {
		t.Fatal("ordinary launch activated guest playback")
	}
}

func TestNativeGuestUsesProductionPlayExactlyOnceAfterDetail(t *testing.T) {
	target := home + "watch/sm12345"
	var stages []string
	g := &nativeGuestRun{target: target, backend: "mf", launched: time.Now(),
		write: func(name string, _ any) { stages = append(stages, name) }}
	// Production Play still routes through its normal progress guard. Ending
	// the test browser's session keeps the queued request from opening a window.
	b := &browser{nativeGuest: g, playMode: nativePlayback, librarySessionEnding: true}
	route := routeFor(target)
	b.playNativeGuestDetail(route)
	g.navigating, b.busy = true, true
	b.playNativeGuestDetail(route)
	b.busy = false
	b.playNativeGuestDetail(routeFor(home + "watch/sm12346"))
	if b.playbackRequest != 0 || len(stages) != 0 {
		t.Fatal("an unrelated, unready or non-GUI detail launched playback")
	}
	b.playNativeGuestDetail(route)
	b.playNativeGuestDetail(route)
	if b.playbackRequest != 1 || len(stages) != 1 || stages[0] != "start.json" {
		t.Fatalf("production handler requests %d, receipts %v", b.playbackRequest, stages)
	}
	b.nativeGuest = nil
	b.playNativeGuestDetail(route)
	if b.playbackRequest != 1 {
		t.Fatal("ordinary detail paint started autoplay")
	}
}

func TestNativeGuestWaitsForGUIAndSetup(t *testing.T) {
	g := &nativeGuestRun{}
	// No desktop or catalog is used in this unit test.
	b := &browser{nativeGuest: g, closed: true}
	g.guiReady = true
	b.maybeOpenNativeGuestDetail()
	if g.navigating {
		t.Fatal("GUI notification advanced a run before browser setup")
	}
	g.guiReady, g.setup = false, true
	b.maybeOpenNativeGuestDetail()
	if g.navigating {
		t.Fatal("configured run advanced before the GUI's first paint")
	}
	g.guiReady = true
	b.maybeOpenNativeGuestDetail()
	if !g.navigating {
		t.Fatal("ready GUI and configured browser did not schedule navigation")
	}
}

func TestNativeGuestRefusesFailedPublicDetail(t *testing.T) {
	g := &nativeGuestRun{target: home + "watch/sm12345", navigating: true, quit: func() {}}
	for range 2 {
		g.playDetail(routeFor(g.target), false, errors.New("synthetic public lookup refusal"), nativePlayback,
			func(string) { t.Fatal("refused detail proceeded to Play") })
	}
	if g.dispatched || g.reason != "public-detail-unavailable" {
		t.Fatalf("wrong rejected detail state: %+v", g)
	}
}

func TestNativeGuestReceiptsAndProfileAreBoundedAndExclusive(t *testing.T) {
	for _, name := range []string{"APPDATA", "LOCALAPPDATA", "MYGO_NATIVE_BACKEND", "MYGO_GENERATE", "MYGO_COMPARE_NATIVE_GEOMETRY", "MYGO_UNCAPPED"} {
		t.Setenv(name, "")
	}
	dir := filepath.Join(t.TempDir(), "run")
	args := []string{"--diagnostic-guest-play", "sm12345", "--diagnostic-run-dir", dir}
	b := &browser{nativeComparisonUI: true}
	if err := b.configureNativeGuest(args); err != nil {
		t.Fatal(err)
	}
	if b.nativeGeometry != nil {
		t.Fatal("automatic geometry was enabled without the flag")
	}
	g := b.nativeGuest
	defer func() {
		if g.records != nil {
			_ = b.finishNativeGuest(nil)
		}
	}()
	profile := filepath.Join(dir, "roaming", "NiconicoDesktopMyGo")
	if mode, err := loadPlayback(filepath.Join(profile, "playback.json")); err != nil || mode != nativePlayback {
		t.Fatalf("wrong isolated mode %s %v", mode, err)
	}
	if os.Getenv("APPDATA") != filepath.Join(dir, "roaming") || os.Getenv("LOCALAPPDATA") != filepath.Join(dir, "local") {
		t.Fatal("guest app paths escaped the new directory")
	}
	quits := 0
	g.quit = func() { quits++ }
	g.navigating = true
	g.playDetail(routeFor(g.target), false, nil, nativePlayback, func(string) {})
	g.observePosition(0, false, [2]int{1920, 1080})
	g.observePosition(guestLimit, false, [2]int{1920, 1080})
	if quits != 0 || g.positionObserved {
		t.Fatal("unconfirmed media position was admitted")
	}
	g.observePosition(guestWarmup, true, [2]int{1920, 1080})
	g.observePosition(guestLimit, true, [2]int{1920, 1080})
	g.observePosition(guestLimit+time.Second, true, [2]int{1920, 1080})
	if quits != 1 {
		t.Fatalf("limit requested %d quits", quits)
	}
	if _, err := os.Stat(filepath.Join(dir, "termination.json")); !os.IsNotExist(err) {
		t.Fatal("termination was written before the app returned")
	}
	err := b.finishNativeGuest(nil)
	g.records = nil
	if err != nil {
		t.Fatal(err)
	}
	load := func(name string) nativeGuestReceipt {
		t.Helper()
		var result nativeGuestReceipt
		data, err := os.ReadFile(filepath.Join(dir, name+".json"))
		if err != nil || json.Unmarshal(data, &result) != nil {
			t.Fatalf("missing or invalid %s receipt: %v", name, err)
		}
		return result
	}
	if load("start").Stage != "detail-play-dispatched" || load("ready").PositionMS != nil ||
		dereferencePosition(load("warmup")) != guestWarmup.Milliseconds() {
		t.Fatal("wrong dispatcher or confirmed-position receipts")
	}
	end := load("termination")
	if !end.CleanAppExit || end.Reason != "app-position-at-12m" || dereferencePosition(end) != guestLimit.Milliseconds() {
		t.Fatalf("wrong termination receipt: %+v", end)
	}
	if err := (&browser{nativeComparisonUI: true}).configureNativeGuest(args); err == nil || load("termination").Reason != end.Reason {
		t.Fatal("an existing run directory was reused")
	}
}

func dereferencePosition(receipt nativeGuestReceipt) int64 {
	if receipt.PositionMS == nil {
		return -1
	}
	return *receipt.PositionMS
}

func TestNativeGuestTerminalPreservesDecisionBeforeTeardown(t *testing.T) {
	hls := &hlsTerminalEvidence{origin: time.Now(), drained: make(chan struct{})}
	state := video.MPVTerminal{EOFKnown: true, EOF: true, EOFTrueNS: new(hls.stamp())}
	g := &nativeGuestRun{captureTerminal: true, quit: func() {}}
	n := &nativePlayer{relay: &hlsRelay{terminal: hls}, terminalSnapshot: func() video.MPVTerminal { return state }}
	g.endBeforeLimit(n, time.Second, time.Minute, true)
	hls.observeStop()
	hls.serverStopped()
	state.Closed, state.ClosedNS = true, new(hls.stamp())
	g.terminal.captureAfterAppRun()
	s := g.terminal
	if g.reason != "ended-before-limit" || s.DecisionNS == nil || *s.MPV.EOFTrueNS > *s.DecisionNS ||
		s.MPV.EndFileEvents != 0 || s.MPV.Closed || s.HLS.Drained ||
		!s.MPVAfterShutdown.Closed || *s.MPVAfterShutdown.ClosedNS < *s.DecisionNS ||
		!s.HLSAfterShutdown.Drained || *s.HLSAfterShutdown.StopObservedNS < *s.DecisionNS {
		t.Fatalf("decision and teardown evidence were conflated: %+v", s)
	}
}
