package main

import (
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"

	"github.com/sh4869221b/niconico-desktop-mygo/internal/delivery"
	"github.com/sh4869221b/niconico-mygo-shared/mygo/ui"
)

func TestNativeQualityMenuSavesExplicitChoiceEvenIfSwitchFails(t *testing.T) {
	path := filepath.Join(t.TempDir(), "playback.json")
	if err := os.WriteFile(path, []byte(`{"player":"native"}`), 0600); err != nil {
		t.Fatal(err)
	}
	loaded, err := loadPlayback(path)
	if err != nil || loaded.Player != nativePlayback || loaded.streamQuality() != delivery.Auto {
		t.Fatalf("old settings did not restore Auto: %+v, %v", loaded, err)
	}
	b := &browser{playbackPath: path, playMode: loaded.Player, nativeQuality: loaded.streamQuality()}
	p := &playerWindow{target: home + "watch/sm9", mode: nativePlayback, native: &nativePlayer{}}
	b.player = p
	var switches []delivery.Quality
	view := ui.NewTester(func(c *ui.Context) {
		b.drawNativeQuality(c, p, p.native, func(open *playerWindow, previous *nativePlayer, quality delivery.Quality) {
			if open != p || previous != open.native {
				t.Fatal("switch was dispatched for a different player")
			}
			switches = append(switches, quality)
			state := b.captureNativeQuality(previous, routeFor(p.target))
			attempt := newNativeAttempt(routeFor(p.target), state.at, state.paused, func() {})
			attempt.quality, attempt.loadingStream = quality, false
			attempt.failStream("fixture switch failed")
			open.native = attempt
		})
	}, 320, 160)
	for _, quality := range []delivery.Quality{delivery.High, delivery.Economy, delivery.Auto} {
		chooseSearchOption(t, view, "配信画質", int(quality))
		saved, err := loadPlayback(path)
		if err != nil || saved.Player != nativePlayback || saved.streamQuality() != quality || string(saved.NativeQuality) != savedQuality[quality] {
			t.Fatalf("choice %d not restored from file: %+v, %v", quality, saved, err)
		}
		if b.nativeQuality != quality || p.native.quality != quality || b.nativeQualityNotice != "" {
			t.Fatalf("failed switch lost the explicit choice %d", quality)
		}
	}
	if want := []delivery.Quality{delivery.High, delivery.Economy, delivery.Auto}; !slices.Equal(switches, want) {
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
	updates.Go(func() { browserForQuality.rememberNativeQuality(delivery.High) })
	updates.Wait()
	prefs, err := loadPlayback(path)
	if err != nil || prefs.Player != webPlayback || prefs.streamQuality() != delivery.High {
		t.Fatalf("concurrent updates erased a preference: %+v, %v", prefs, err)
	}
}

func TestOpeningWithRememberedHighQualityUsesCurrentPermissions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "playback.json")
	b := &browser{playbackPath: path}
	b.rememberNativeQuality(delivery.High)
	prefs, err := loadPlayback(path)
	if err != nil || prefs.streamQuality() != delivery.High || prefs.Player != webPlayback {
		t.Fatalf("restart did not recover remembered High and the default player: %+v, %v", prefs, err)
	}
	v := []delivery.Track{{ID: "premium", QualityLevel: 9}, {ID: "guest", QualityLevel: 1, IsAvailable: true}}
	a := []delivery.Track{{ID: "audio", IsAvailable: true}}
	if got, want := delivery.Outputs(v, a, prefs.streamQuality()), delivery.Outputs(v, a, delivery.Auto); len(got) != 1 || got[0][0] != "guest" || !slices.Equal(got, want) {
		t.Fatalf("guest playback did not use the permitted output: %v, default=%v", got, want)
	}
	v[0].IsAvailable = true
	if got := delivery.Outputs(v, a, prefs.streamQuality()); len(got) != 1 || got[0][0] != "premium" {
		t.Fatalf("opening as a member lost the high preference: %v", got)
	}
	if saved, err := loadPlayback(path); err != nil || saved.streamQuality() != delivery.High {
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
	b.rememberNativeQuality(delivery.Economy)
	if b.nativeQuality != delivery.Economy || b.nativeQualityNotice == "" {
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
	if err != nil || prefs.Player != nativePlayback || prefs.streamQuality() != delivery.Auto {
		t.Fatalf("unknown quality changed the default player: %+v, %v", prefs, err)
	}
	b := &browser{playbackPath: path, playMode: nativePlayback}
	b.changePlayback(webPlayback)
	saved, err := loadPlayback(path)
	if err != nil || saved.Player != webPlayback || saved.streamQuality() != delivery.Auto || len(saved.NativeQuality) == 0 {
		t.Fatalf("mode write discarded another version's quality preference: %+v, %v", saved, err)
	}
}
