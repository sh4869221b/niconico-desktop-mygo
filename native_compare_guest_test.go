//go:build mygo_compare_native_ui && mygo_mf_stall_observer && !mygo_mf_stall_fixture

package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestNativeGuestArgumentsRequireModePublicIDAndNewRunPath(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "fresh")
	valid := []string{"--diagnostic-guest-play", "SM22327294", "--diagnostic-run-dir", dir}
	for _, test := range []struct{ input, id string }{{"SM22327294", "sm22327294"}, {"sm22519437", "sm22519437"}, {"SM22519437", "sm22519437"}} {
		args := []string{"--diagnostic-guest-play", test.input, "--diagnostic-run-dir", dir}
		got, err := parseNativeGuestOptions(args, true)
		if err != nil || got.target != home+"watch/"+test.id || got.dir != dir {
			t.Fatalf("wrong run options for %q: %+v %v", test.input, got, err)
		}
		if got, err := parseNativeGuestOptions(args, false); err == nil || got.target != "" {
			t.Fatalf("admitted %q without comparison mode", test.input)
		}
	}
	for _, args := range [][]string{
		{"--diagnostic-guest-play", "sm12345", "--diagnostic-run-dir", dir}, {"--diagnostic-guest-play"},
		{"--diagnostic-guest-play", "sm22519438", "--diagnostic-run-dir", dir},
		{"--diagnostic-guest-play", "ſm22519437", "--diagnostic-run-dir", dir},
		{"--diagnostic-guest-play", home + "watch/sm22519437", "--diagnostic-run-dir", dir},
		{"--diagnostic-guest-play", "sm22519437?from=8", "--diagnostic-run-dir", dir},
		{"--diagnostic-guest-play", "https://example.test/watch/sm22327294", "--diagnostic-run-dir", dir},
		{"--diagnostic-guest-play", "sm22327294?from=8", "--diagnostic-run-dir", dir},
		{"--diagnostic-guest-play", "sm22327294/extra", "--diagnostic-run-dir", dir},
		{"--diagnostic-guest-play", "12345", "--diagnostic-run-dir", dir},
		{"--diagnostic-guest-play", "sm22327294", "--diagnostic-run-dir", "relative"},
		append(append([]string{}, valid...), "--diagnostic-auto-geometry"),
	} {
		if got, err := parseNativeGuestOptions(args, true); err == nil || got.target != "" {
			t.Fatalf("unexpectedly admitted %q", args)
		}
	}
	if got, err := parseNativeGuestOptions([]string{home + "watch/sm22519437"}, true); err != nil || got.target != "" {
		t.Fatal("ordinary launch activated guest playback")
	}
	b := &browser{nativeComparisonUI: true}
	if err := b.configureNativeGuest([]string{"--diagnostic-guest-play", "sm22519438", "--diagnostic-run-dir", dir}); err == nil || b.nativeGuest != nil {
		t.Fatal("unapproved video configured a guest run")
	}
	t.Setenv("MYGO_NATIVE_BACKEND", "libmpv")
	if err := b.configureNativeGuest([]string{"--diagnostic-guest-play", "sm22519437", "--diagnostic-run-dir", dir}); err == nil || b.nativeGuest != nil {
		t.Fatal("guest run allowed a backend override")
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("rejected launch created a guest run directory")
	}
}

func TestNativeGuestUsesProductionPlayExactlyOnceAfterDetail(t *testing.T) {
	target := home + "watch/sm22519437"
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
	b.playNativeGuestDetail(routeFor(home + "watch/sm22327294"))
	if b.playbackRequest != 0 || len(stages) != 0 {
		t.Fatal("an unrelated, unready or non-GUI detail launched playback")
	}
	b.playNativeGuestDetail(route)
	b.playNativeGuestDetail(route)
	if b.playbackRequest != 1 || len(stages) != 1 || stages[0] != "start.json" {
		t.Fatalf("production handler requests %d, receipts %v", b.playbackRequest, stages)
	}
	if g.probe == nil {
		t.Fatal("Play did not arm the observer")
	}
	g.probe.FinishGuest()
	b.nativeGuest = nil
	b.playNativeGuestDetail(route)
	if b.playbackRequest != 1 {
		t.Fatal("ordinary detail paint started autoplay")
	}
}

func TestNativeGuestNewTargetStillRequiresHigh(t *testing.T) {
	target := home + "watch/sm22519437"
	g := &nativeGuestRun{target: target, dispatched: true, quit: func() {}}
	b := &browser{nativeGuest: g}
	p := &playerWindow{target: target, mode: nativePlayback}
	b.observeNativeGuestPlayback(p, &nativePlayer{quality: qualityAuto}, nil, 0, false)
	if g.reason != "player-changed" || g.attempt != nil {
		t.Fatal("guest measurement accepted a different quality")
	}
}

func TestNativeGuestWarmContextIsExplicitAndArmedByPlay(t *testing.T) {
	for _, value := range []string{"", "1", "yes"} {
		t.Run("value="+value, func(t *testing.T) {
			enabled, err := parseNativeGuestContext(value)
			if value == "yes" {
				if enabled || err == nil {
					t.Fatal("invalid context mode was accepted")
				}
				return
			}
			if err != nil || enabled != (value == "1") {
				t.Fatal("wrong context mode")
			}
			target := home + "watch/sm22327294"
			g := &nativeGuestRun{target: target, navigating: true, presentContext: enabled,
				write: func(string, any) {}}
			b := &browser{nativeGuest: g, playMode: nativePlayback, librarySessionEnding: true}
			b.playNativeGuestDetail(routeFor(target))
			b.playNativeGuestDetail(routeFor(target))
			if g.probe == nil {
				t.Fatal("production Play did not arm the observer")
			}
			measurement := g.probe.FinishGuest()
			if b.playbackRequest != 1 || (measurement.Warm.Flight != nil) != enabled {
				t.Fatal("wrong number of observations or wrong context opt-in")
			}
		})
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
	g := &nativeGuestRun{target: home + "watch/sm22327294", navigating: true, quit: func() {}}
	for range 2 {
		g.playDetail(routeFor(g.target), false, errors.New("synthetic public lookup refusal"), nativePlayback,
			func(string) { t.Fatal("refused detail proceeded to Play") })
	}
	if g.dispatched || g.reason != "public-detail-unavailable" {
		t.Fatalf("wrong rejected detail state: %+v", g)
	}
}

func TestNativeGuestReceiptsAndProfileAreBoundedAndExclusive(t *testing.T) {
	for _, name := range []string{"APPDATA", "LOCALAPPDATA", "MYGO_NATIVE_BACKEND", "MYGO_GENERATE", "MYGO_COMPARE_NATIVE_GEOMETRY", "MYGO_UNCAPPED", "MYGO_MF_STALL_CONTEXT"} {
		t.Setenv(name, "")
	}
	dir := filepath.Join(t.TempDir(), "run")
	args := []string{"--diagnostic-guest-play", "sm22519437", "--diagnostic-run-dir", dir}
	b := &browser{nativeComparisonUI: true}
	if err := b.configureNativeGuest(args); err != nil {
		t.Fatal(err)
	}
	if b.nativeGuest.probe != nil {
		t.Fatal("observer initialized before Play")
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
	display, err := loadNativeDisplay(filepath.Join(profile, "native-display.json"))
	if err != nil || display.Danmaku != "show" || display.HideComments || display.StopCommentFollow {
		t.Fatalf("wrong isolated comment settings: %+v %v", display, err)
	}
	audio, err := loadNativeAudio(filepath.Join(profile, "native-audio.json"))
	if err != nil || audio.Volume != defaultNativeVolume || audio.Muted {
		t.Fatalf("wrong isolated audio settings: %+v %v", audio, err)
	}
	if disabled, err := loadHistoryRecording(filepath.Join(profile, "history.json")); err != nil || !disabled {
		t.Fatalf("guest history was not disabled: disabled=%v err=%v", disabled, err)
	}
	if os.Getenv("APPDATA") != filepath.Join(dir, "roaming") || os.Getenv("LOCALAPPDATA") != filepath.Join(dir, "local") {
		t.Fatal("guest app paths escaped the new directory")
	}
	quits := 0
	g.quit = func() { quits++ }
	g.navigating = true
	g.playDetail(routeFor(g.target), false, nil, nativePlayback, func(string) {})
	size := [2]int{640, 480}
	g.observePosition(0, false, size)
	g.observePosition(guestLimit, false, size)
	if quits != 0 || g.positionObserved {
		t.Fatal("unconfirmed media position was admitted")
	}
	g.observePosition(guestWarmup, true, size)
	g.observePosition(guestLimit, true, size)
	g.observePosition(guestLimit+time.Second, true, size)
	if quits != 1 {
		t.Fatalf("limit requested %d quits", quits)
	}
	if _, err := os.Stat(filepath.Join(dir, "termination.json")); !os.IsNotExist(err) {
		t.Fatal("termination was written before the app returned")
	}
	err = b.finishNativeGuest(nil)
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
	if !end.CleanAppExit || end.Reason != "app-position-at-12m" || end.VideoSize != size ||
		dereferencePosition(end) != (12*time.Minute).Milliseconds() {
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
