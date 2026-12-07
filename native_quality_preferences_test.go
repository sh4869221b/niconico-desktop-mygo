package main

import (
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestNativeQualityMenuSavesExplicitChoiceEvenIfSwitchFails(t *testing.T) {
	path := filepath.Join(t.TempDir(), "playback.json")
	if err := os.WriteFile(path, []byte(`{"player":"native"}`), 0600); err != nil {
		t.Fatal(err)
	}
	loaded, err := loadPlayback(path)
	if err != nil || loaded.Player != nativePlayback || loaded.streamQuality() != qualityAuto {
		t.Fatalf("old settings did not restore Auto: %+v, %v", loaded, err)
	}
	b := &browser{playbackPath: path, playMode: loaded.Player, nativeQuality: loaded.streamQuality()}
	p := &playerWindow{target: home + "watch/sm9", mode: nativePlayback, native: &nativePlayer{}}
	b.player = p
	var switches []streamQuality
	current := ui.NewSignal(p.native)
	view := ui.NewTester(func() {
		ui.DynamicOn(current.Get, func(n *nativePlayer) {
			b.drawNativeQuality(p, n, func(open *playerWindow, previous *nativePlayer, quality streamQuality) {
				if open != p || previous != open.native {
					t.Fatal("switch was dispatched for a different player")
				}
				switches = append(switches, quality)
				state := b.captureNativeQuality(previous, routeFor(p.target))
				attempt := newNativeAttempt(routeFor(p.target), state.at, state.paused, func() {})
				attempt.quality, attempt.loadingStream = quality, false
				state.apply(attempt)
				attempt.failStream("fixture switch failed")
				open.native = attempt
				current.Set(attempt)
			})
		})
	}, 320, 160)
	for _, quality := range []streamQuality{qualityHigh, qualityEconomy, qualityAuto} {
		chooseSearchOption(t, view, "配信画質", int(quality))
		saved, err := loadPlayback(path)
		if err != nil || saved.Player != nativePlayback || saved.streamQuality() != quality || string(saved.NativeQuality) != savedQuality[quality] {
			t.Fatalf("choice %d not restored from file: %+v, %v", quality, saved, err)
		}
		if b.nativeQuality != quality || p.native.quality != quality || b.nativeQualityNotice != "" {
			t.Fatalf("failed switch lost the explicit choice %d", quality)
		}
	}
	if want := []streamQuality{qualityHigh, qualityEconomy, qualityAuto}; !slices.Equal(switches, want) {
		t.Fatalf("quality menu dispatched %v, expected %v", switches, want)
	}
}

func TestNativeQualityAndPlayerSettingsSerializeTogether(t *testing.T) {
	path := filepath.Join(t.TempDir(), "playback.json")
	if err := os.WriteFile(path, []byte(`{"player":"native"}`), 0600); err != nil {
		t.Fatal(err)
	}
	browserForMode := &browser{playbackPath: path, playMode: nativePlayback}
	browserForQuality := &browser{playbackPath: path, playMode: nativePlayback}
	var updates sync.WaitGroup
	updates.Go(func() { browserForMode.changePlayback(webPlayback) })
	updates.Go(func() { browserForQuality.rememberNativeQuality(qualityHigh) })
	updates.Wait()
	prefs, err := loadPlayback(path)
	if err != nil || prefs.Player != webPlayback || prefs.streamQuality() != qualityHigh {
		t.Fatalf("concurrent updates erased a preference: %+v, %v", prefs, err)
	}
}

func TestOpeningWithRememberedHighQualityUsesCurrentPermissions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "playback.json")
	b := &browser{playbackPath: path}
	b.rememberNativeQuality(qualityHigh)
	prefs, err := loadPlayback(path)
	if err != nil || prefs.streamQuality() != qualityHigh || prefs.Player != webPlayback {
		t.Fatalf("restart did not recover remembered High and the default player: %+v, %v", prefs, err)
	}
	v := []mediaTrack{{ID: "premium", QualityLevel: 9}, {ID: "guest", QualityLevel: 1, IsAvailable: true}}
	a := []mediaTrack{{ID: "audio", IsAvailable: true}}
	if got, want := qualityOutputs(v, a, prefs.streamQuality()), qualityOutputs(v, a, qualityAuto); len(got) != 1 || got[0][0] != "guest" || !slices.Equal(got, want) {
		t.Fatalf("guest playback did not use the permitted output: %v, default=%v", got, want)
	}
	v[0].IsAvailable = true
	if got := qualityOutputs(v, a, prefs.streamQuality()); len(got) != 1 || got[0][0] != "premium" {
		t.Fatalf("opening as a member lost the high preference: %v", got)
	}
	if saved, err := loadPlayback(path); err != nil || saved.streamQuality() != qualityHigh {
		t.Fatalf("resolved output overwrote the preference: %+v, %v", saved, err)
	}
}

func TestNativeQualitySaveProtectsUnreadablePlaybackFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "playback.json")
	const invalid = `{"player":"native",`
	if err := os.WriteFile(path, []byte(invalid), 0600); err != nil {
		t.Fatal(err)
	}
	b := &browser{playbackPath: path}
	b.rememberNativeQuality(qualityEconomy)
	if b.nativeQuality != qualityEconomy || b.nativeQualityNotice == "" {
		t.Fatal("failed save did not retain the session choice and expose its status")
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != invalid {
		t.Fatalf("unreadable settings were changed: %s, %v", data, err)
	}
}

func TestUnknownSavedQualityKeepsPlaybackMode(t *testing.T) {
	path := filepath.Join(t.TempDir(), "playback.json")
	const futureQuality = `{"future":"quality"}`
	if err := os.WriteFile(path, []byte(`{"player":"native","nativeQuality":`+futureQuality+`}`), 0600); err != nil {
		t.Fatal(err)
	}
	prefs, err := loadPlayback(path)
	if err != nil || prefs.Player != nativePlayback || prefs.streamQuality() != qualityAuto {
		t.Fatalf("unknown quality changed the default player: %+v, %v", prefs, err)
	}
	b := &browser{playbackPath: path, playMode: nativePlayback}
	b.changePlayback(webPlayback)
	saved, err := loadPlayback(path)
	if err != nil || saved.Player != webPlayback || saved.streamQuality() != qualityAuto || len(saved.NativeQuality) == 0 {
		t.Fatalf("mode write discarded another version's quality preference: %+v, %v", saved, err)
	}
}
