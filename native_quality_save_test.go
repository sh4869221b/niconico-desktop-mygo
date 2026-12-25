package main

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/sh4869221b/niconico-desktop-mygo/internal/delivery"
	"github.com/sh4869221b/niconico-mygo-shared/mygo/ui"
)

func TestQualitySwitchRunsBeforePreferenceLockIsReleased(t *testing.T) {
	path := filepath.Join(t.TempDir(), "playback.json")
	if err := os.WriteFile(path, []byte(`{"player":"native","nativeQuality":"auto"}`), 0600); err != nil {
		t.Fatal(err)
	}
	b := &browser{playbackPath: path, playMode: nativePlayback}
	receive := qualitySaveTestDispatch(t, b)
	s, err := testNativePlaybackStream()
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.Pause()
	s.Seek(17 * time.Second)
	s.SetVolume(.43)
	s.SetMuted(true)
	p := &playerWindow{target: home + "watch/sm9", mode: nativePlayback, native: &nativePlayer{stream: s}}
	b.player = p
	var switches []delivery.Quality
	view := ui.NewTester(func(c *ui.Context) {
		b.drawNativeQuality(c, p, p.native, func(open *playerWindow, old *nativePlayer, quality delivery.Quality) {
			state := b.captureNativeQuality(old, routeFor(p.target))
			if open != p || old != open.native || state.at != 17*time.Second || !state.paused || state.volume != .43 || !state.muted {
				t.Fatal("switch lost position, pause or audio state")
			}
			switches = append(switches, quality)
			old.quality = quality
		})
	}, 320, 160)
	unlock := holdLibraryTestLock(t, path)
	chooseSearchOption(t, view, "配信画質", int(delivery.High))
	if !slices.Equal(switches, []delivery.Quality{delivery.High}) || b.nativeQuality != delivery.High || !b.nativeQualitySaves.running {
		t.Fatal("the quality selection did not switch immediately")
	}
	chooseSearchOption(t, view, "配信画質", int(delivery.Economy))
	chooseSearchOption(t, view, "配信画質", int(delivery.Auto))
	if !slices.Equal(switches, []delivery.Quality{delivery.High, delivery.Economy, delivery.Auto}) ||
		b.nativeQualitySaves.pending != savedQuality[delivery.Auto] {
		t.Fatal("rapid actions lost a callback or did not retain the latest choice")
	}
	// The lock holder changes the player mode while the UI is selecting
	// quality. Neither the in-progress save nor its successor may undo it.
	if err := os.WriteFile(path, []byte(`{"player":"webview","nativeQuality":"auto"}`), 0600); err != nil {
		t.Fatal(err)
	}
	b.player = nil
	if b.requestNativeQualityClose() {
		t.Fatal("ordinary exit did not await the queued quality preference")
	}
	unlock()
	receive()
	receive()
	saved, err := loadPlayback(path)
	if err != nil || saved.Player != webPlayback || saved.streamQuality() != delivery.Auto ||
		string(saved.NativeQuality) != savedQuality[delivery.Auto] || !b.requestNativeQualityClose() {
		t.Fatalf("reopened settings lost quality or external player mode: %+v, %v", saved, err)
	}
}

func TestAsyncQualitySaveFailureKeepsSessionChoiceAndCorruptFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "playback.json")
	const invalid = `{"player":"native",`
	if err := os.WriteFile(path, []byte(invalid), 0600); err != nil {
		t.Fatal(err)
	}
	b := &browser{playbackPath: path}
	receive := qualitySaveTestDispatch(t, b)
	p := &playerWindow{target: home + "watch/sm9", mode: nativePlayback, native: &nativePlayer{}}
	b.player = p
	view := ui.NewTester(func(c *ui.Context) {
		b.drawNativeQuality(c, p, p.native, func(open *playerWindow, old *nativePlayer, quality delivery.Quality) {
			// The playback change failed, but its requested quality still
			// belongs to the current session and subsequent restarts.
			old.quality = quality
			old.failStream("fixture switch failed")
		})
	}, 320, 160)
	p.native.cancel = func() {}
	chooseSearchOption(t, view, "配信画質", int(delivery.High))
	if b.requestNativeQualityClose() {
		t.Fatal("ordinary exit did not await the pending save")
	}
	receive()
	contents, err := os.ReadFile(path)
	if err != nil || string(contents) != invalid || b.nativeQuality != delivery.High ||
		p.native.status == "" || b.nativeQualityNotice == "" || b.saveCloseNotice == "" || b.nativeQualitySaves.closing {
		t.Fatal("save failure overwrote the damaged file or hid the explicit session choice")
	}
}

func qualitySaveTestDispatch(t *testing.T, b *browser) func() {
	t.Helper()
	queue := make(chan func(), 2)
	b.startNativeQualitySaves(func(fn func()) { queue <- fn })
	return func() {
		t.Helper()
		select {
		case fn := <-queue:
			fn()
		case <-time.After(5 * time.Second):
			t.Fatal("no quality save result")
		}
	}
}
