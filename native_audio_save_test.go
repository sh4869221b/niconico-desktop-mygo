package main

import (
	"errors"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestNativeAudioControlsCoalesceAndKeepLatestDuringClose(t *testing.T) {
	path := filepath.Join(t.TempDir(), "playback.json")
	tagBackSynctest(t, func(t *testing.T) {
		stream, err := testNativePlaybackStream()
		if err != nil {
			t.Fatal(err)
		}
		defer stream.Close()
		p := &playerWindow{native: &nativePlayer{stream: stream, recorded: true}}
		b := &browser{nativeVolume: 80, playbackPath: path, player: p}
		b.applyNativeAudio(stream)
		pump := startAudioSaveTest(b)
		s := b.nativeAudioSaves
		write := s.write
		var started []nativeAudioPreferences
		release := make(chan struct{})
		defer close(release)
		s.write = func(prefs nativeAudioPreferences) error {
			started = append(started, prefs)
			if len(started) == 1 {
				<-release
			}
			return write(prefs)
		}
		view := ui.NewTester(func() { b.drawPlayer(p) }, 960, 560)
		focusNativeAudioSlider(t, view)
		for range 10 {
			view.Key(0, ui.KeyLeft)
		}
		pump()
		if stream.Volume() != .70 || len(started) != 0 {
			t.Fatal("key volume changes waited for, or wrote to, storage")
		}
		time.Sleep(nativeAudioSaveDelay)
		pump()
		if len(started) != 1 || started[0].Volume != 70 {
			t.Fatalf("10 keys started unexpected writes: %+v", started)
		}

		slider, ok := view.AccessNamed("音量")
		if !ok || slider.Offscreen {
			t.Fatal("volume slider missing")
		}
		x, y := slider.Bounds.X, slider.Bounds.Y+slider.Bounds.H/2
		view.Press(ui.Point{X: x + slider.Bounds.W*.7, Y: y}, 0)
		for i := 6; i > 1; i-- {
			view.MoveTo(ui.Point{X: x + slider.Bounds.W*float32(i)/10, Y: y})
		}
		view.Release(ui.Point{X: x + slider.Bounds.W*.2, Y: y})
		if err := view.Click("ミュート"); err != nil {
			t.Fatal(err)
		}
		if !stream.Muted() || stream.Volume() == .70 || len(started) != 1 {
			t.Fatal("a blocked writer held up the drag or mute")
		}
		last := nativeAudioPreferences{b.nativeVolume, b.nativeMuted}
		next, err := testNativePlaybackStream()
		if err != nil {
			t.Fatal(err)
		}
		defer next.Close()
		b.applyNativeAudio(next)
		if next.Volume() != last.Volume/100 || next.Muted() != last.Muted {
			t.Fatal("a replacement player did not use the latest settings")
		}

		closes := 0
		if s.requestClose(func() { closes++ }) || closes != 0 {
			t.Fatal("normal exit did not wait for the last settings")
		}
		release <- struct{}{}
		pump()
		got, err := loadNativeAudio(b.nativeAudioPath())
		if err != nil || got != last || len(started) != 2 || closes != 1 {
			t.Fatalf("close/reopen: persisted %+v, want %+v, writes %+v, closes %d (%v)", got, last, started, closes, err)
		}
		time.Sleep(nativeAudioSaveDelay)
		pump()
		if len(started) != 2 || !s.requestClose(nil) {
			t.Fatal("a stale timer wrote settings after the close flush")
		}
	})
}

func TestNativeAudioSaveFailureCanRetryAndSessionFlushesPendingValue(t *testing.T) {
	path := filepath.Join(t.TempDir(), "playback.json")
	tagBackSynctest(t, func(t *testing.T) {
		b := &browser{nativeVolume: 30, playbackPath: path}
		pump := startAudioSaveTest(b)
		s := b.nativeAudioSaves
		write := s.write
		s.write = func(nativeAudioPreferences) error { return errors.New("fixture disk error") }
		b.saveNativeAudio()
		time.Sleep(nativeAudioSaveDelay)
		pump()
		if b.nativeAudioNotice == "" || !s.failed || s.pending || s.inFlight != nil {
			t.Fatal("failed write did not finish and report the error")
		}
		s.write = write
		b.nativeMuted = true
		b.saveNativeAudio()
		time.Sleep(nativeAudioSaveDelay)
		pump()
		got, err := loadNativeAudio(b.nativeAudioPath())
		if err != nil || got != (nativeAudioPreferences{30, true}) || b.nativeAudioNotice != "" || s.failed {
			t.Fatalf("next explicit change did not recover: %+v (%v)", got, err)
		}
		b.nativeVolume = 22
		b.saveNativeAudio()
		s.finishSession()
		pump()
		got, err = loadNativeAudio(b.nativeAudioPath())
		if err != nil || got != (nativeAudioPreferences{22, true}) {
			t.Fatalf("session ending did not persist the queued value: %+v (%v)", got, err)
		}
	})
}

func TestNativeAudioCloseStaysOpenAfterPersistentWriteFailure(t *testing.T) {
	path := filepath.Join(t.TempDir(), "playback.json")
	tagBackSynctest(t, func(t *testing.T) {
		b := &browser{nativeVolume: 50, playbackPath: path}
		pump := startAudioSaveTest(b)
		s := b.nativeAudioSaves
		writes, closes := 0, 0
		s.write = func(nativeAudioPreferences) error {
			writes++
			return errors.New("fixture disk error")
		}
		b.saveNativeAudio()
		time.Sleep(nativeAudioSaveDelay)
		pump()
		if b.requestAppSaveClose(func() { closes++ }) {
			t.Fatal("normal close did not retry the previous failure")
		}
		pump()
		if writes != 2 || closes != 0 || b.nativeAudioNotice == "" || b.saveCloseNotice == "" || b.resumingSaveClose != nil {
			t.Fatalf("persistent error resulted in %d writes and %d closes", writes, closes)
		}
	})
}

func TestAppSaveCloseStartsLibraryAndAudioDrainsTogether(t *testing.T) {
	b, receiveLibrary := newLibrarySaveTestBrowser(t, library{})
	b.playbackPath = filepath.Join(filepath.Dir(b.libraryPath), "playback.json")
	p := &playerWindow{}
	b.player = p
	r := routeFor(b.current())
	b.recordVideo(p, r.link, "fixture")
	receiveLibrary()
	p.recordWebSnapshot([]any{r.target, r.key, 27.0, true, 123.0, false}, r)
	callbacks := make(chan func(), 4)
	b.startNativeAudioSaves(func(fn func()) { callbacks <- fn })
	b.nativeVolume, b.nativeMuted = 38, true
	b.saveNativeAudio()
	closes := 0
	if b.requestAppSaveClose(func() { closes++ }) || b.librarySaves.pending != 1 || b.nativeAudioSaves.inFlight == nil {
		t.Fatal("ordinary close did not start both drains before waiting")
	}
	receiveLibrary()
	if closes != 0 || !b.libraryCloseReady {
		t.Fatal("history completion closed before the audio acknowledgment")
	}
	unlock := holdLibraryTestLock(t, b.libraryPath)
	b.pinCurrent()
	p.recordWebSnapshot([]any{r.target, r.key, 31.0, true, 123.0, false}, r)
	if b.librarySaves.pending != 1 {
		t.Fatal("the library did not accept the new pin during the pending close")
	}
	select {
	case fn := <-callbacks:
		fn()
	case <-time.After(5 * time.Second):
		t.Fatal("audio acknowledgment did not arrive")
	}
	if closes != 0 || b.librarySaves.pending != 2 {
		t.Fatal("audio completion skipped a newly accepted pin or final position")
	}
	unlock()
	receiveLibrary()
	receiveLibrary()
	b.continueAppSaveClose()
	l, libErr := loadLibrary(b.libraryPath)
	a, audioErr := loadNativeAudio(b.nativeAudioPath())
	if closes != 1 || libErr != nil || audioErr != nil || len(l.Pins) != 1 || l.History[0].PositionSeconds != 31 || a != (nativeAudioPreferences{38, true}) {
		t.Fatalf("close callbacks=%d; library=%+v (%v), audio=%+v (%v)", closes, l, libErr, a, audioErr)
	}
}

func startAudioSaveTest(b *browser) func() {
	callbacks := make(chan func(), 8)
	b.startNativeAudioSaves(func(fn func()) { callbacks <- fn })
	return func() {
		for {
			synctest.Wait()
			select {
			case callback := <-callbacks:
				callback()
			default:
				return
			}
		}
	}
}

func focusNativeAudioSlider(t *testing.T, view *ui.Tester) {
	t.Helper()
	if err := view.Click("再生位置"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 20 && !view.Focused("音量"); i++ {
		view.Key(0, ui.KeyTab)
	}
	if !view.Focused("音量") {
		t.Fatal("volume control did not accept focus")
	}
}
