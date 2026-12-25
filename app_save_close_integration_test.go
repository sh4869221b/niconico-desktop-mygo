package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/sh4869221b/niconico-desktop-mygo/internal/delivery"
)

func TestAppSaveCloseSessionEndKeepsAudioWaitBounded(t *testing.T) {
	path := filepath.Join(t.TempDir(), "playback.json")
	headlessSynctest(t, func(t *testing.T) {
		b := &browser{nativeVolume: 40, playbackPath: path}
		pump := startAudioSaveTest(b)
		release := make(chan struct{})
		defer close(release)
		started := make(chan struct{})
		b.nativeAudioSaves.write = func(nativeAudioPreferences) error {
			close(started)
			<-release
			return nil
		}
		b.saveNativeAudio()
		resumed := 0
		if b.requestAppSaveClose(func() { resumed++ }) {
			t.Fatal("the audio write should delay ordinary close")
		}
		<-started
		b.librarySessionEnding = true
		start := time.Now()
		b.nativeAudioSaves.finishSession()
		if elapsed := time.Since(start); elapsed != 500*time.Millisecond || resumed != 0 {
			t.Fatalf("session end waited %s and resumed ordinary close %d times", elapsed, resumed)
		}
		release <- struct{}{}
		synctest.Wait()
		pump()
		if resumed != 0 {
			t.Fatal("an audio completion resumed ordinary quit during session shutdown")
		}
	})
}

func TestAppSaveCloseDrainsAllSettingsAndFinalHistory(t *testing.T) {
	for _, failure := range []string{"", "audio", "NG", "quality", "history"} {
		t.Run("failure="+failure, func(t *testing.T) {
			b, receiveLibrary := newLibrarySaveTestBrowser(t, library{})
			root := filepath.Dir(b.libraryPath)
			b.playbackPath = filepath.Join(root, "playback.json")
			b.commentNG.path = filepath.Join(root, "comment-ng.json")
			p := &playerWindow{}
			b.player = p
			r := routeFor(b.current())
			b.recordVideo(p, r.link, "fixture")
			receiveLibrary()
			p.recordWebSnapshot([]any{r.target, r.key, 27.0, true, 123.0, false}, r)

			audio := make(chan func(), 4)
			ng := make(chan func(), 4)
			quality := make(chan func(), 4)
			b.startNativeAudioSaves(func(fn func()) { audio <- fn })
			b.startCommentNGSaves(func(fn func()) { ng <- fn })
			b.startNativeQualitySaves(func(fn func()) { quality <- fn })
			switch failure {
			case "audio":
				b.nativeAudioSaves.write = func(nativeAudioPreferences) error { return errors.New("fixture failure") }
			case "NG":
				corruptSaveCloseFile(t, b.commentNG.path)
			case "quality":
				corruptSaveCloseFile(t, b.playbackPath)
			case "history":
				corruptSaveCloseFile(t, b.libraryPath)
			}
			b.nativeVolume = 40
			b.saveNativeAudio()
			b.nativeVolume, b.nativeMuted = 38, true
			b.saveNativeAudio()
			author := commentAuthor{ID: "123"}
			b.submitCommentNGEdit(&b.settingsNG, commentNGEdit{author, true})
			b.rememberNativeQuality(delivery.High)
			b.rememberNativeQuality(delivery.Economy)
			closes := 0
			if b.requestAppSaveClose(func() { closes++ }) || b.librarySaves.pending != 1 || b.nativeAudioSaves.inFlight == nil ||
				!b.commentNGSaves.closing || !b.nativeQualitySaves.closing {
				t.Fatal("one save drain prevented another from being requested")
			}
			if b.requestAppSaveClose(func() { closes++ }) || b.librarySaves.pending != 1 {
				t.Fatal("a second ordinary close duplicated the final save or skipped a drain")
			}
			// Deliberately leave audio and the final quality value until last.
			receiveLibrary()
			receiveSaveCloseCallback(t, ng)
			receiveSaveCloseCallback(t, quality)
			if closes != 0 {
				t.Fatal("an earlier completion closed the app before the remaining drains")
			}
			receiveSaveCloseCallback(t, audio)
			if closes != 0 {
				t.Fatal("the app closed before the final quality write")
			}
			receiveSaveCloseCallback(t, quality)
			b.continueAppSaveClose()
			if failure != "" {
				notice := b.saveCloseNotice
				if failure == "history" {
					notice = b.librarySaves.message
				}
				if closes != 0 || b.resumingSaveClose != nil || !strings.Contains(notice, "保存でき") {
					t.Fatalf("failed save allowed close or hid the warning: closes=%d notice=%q", closes, notice)
				}
				return
			}
			l, libErr := loadLibrary(b.libraryPath)
			a, audioErr := loadNativeAudio(b.nativeAudioPath())
			prefs, qualityErr := loadPlayback(b.playbackPath)
			blocked, ngErr := loadCommentNG(b.commentNG.path)
			if closes != 1 || libErr != nil || audioErr != nil || qualityErr != nil || ngErr != nil || l.History[0].PositionSeconds != 27 ||
				a != (nativeAudioPreferences{38, true}) || prefs.streamQuality() != delivery.Economy || !blocked.blocked[author] {
				t.Fatalf("reopening after %d closes: history=%+v (%v), audio=%+v (%v), quality=%+v (%v), NG=%+v (%v)",
					closes, l, libErr, a, audioErr, prefs, qualityErr, blocked, ngErr)
			}
		})
	}
}

func corruptSaveCloseFile(t *testing.T, path string) {
	t.Helper()
	if err := os.WriteFile(path, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
}

func receiveSaveCloseCallback(t *testing.T, queue <-chan func()) {
	t.Helper()
	select {
	case fn := <-queue:
		fn()
	case <-time.After(5 * time.Second):
		t.Fatal("a save completion did not arrive")
	}
}
