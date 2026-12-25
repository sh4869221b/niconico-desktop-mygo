package main

import (
	"image"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/sh4869221b/niconico-desktop-mygo/internal/settingsfile"
	"github.com/sh4869221b/niconico-mygo-shared/mygo"
	"github.com/sh4869221b/niconico-mygo-shared/mygo/ui"
)

func newLibrarySaveTestBrowser(t *testing.T, data library) (*browser, func()) {
	t.Helper()
	root := t.TempDir()
	b := &browser{index: 0, showLibrary: true, closeHelpAcknowledged: true,
		libraryPath: filepath.Join(root, "library.json"), historySettingsPath: filepath.Join(root, "history.json"),
		data: data, navigation: []screenRoute{routeFor(home + "watch/sm9")}}
	if err := saveLibrary(b.libraryPath, data); err != nil {
		t.Fatal(err)
	}
	callbacks := make(chan func())
	stopped := make(chan struct{})
	b.startLibrarySaves(func(callback func()) {
		done := make(chan struct{})
		select {
		case <-stopped:
			return
		case callbacks <- func() {
			defer close(done)
			callback()
		}:
		}
		select {
		case <-done:
		case <-stopped:
		}
	})
	t.Cleanup(func() {
		close(b.librarySaves.queue.stop)
		close(stopped)
	})
	return b, func() {
		t.Helper()
		select {
		case callback := <-callbacks:
			callback()
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for a library transaction result")
		}
	}
}

func holdLibraryTestLock(t *testing.T, path string) func() {
	t.Helper()
	acquired, release, result := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	go func() {
		result <- settingsfile.WithLock(path, func() error {
			close(acquired)
			<-release
			return nil
		})
	}()
	select {
	case <-acquired:
	case err := <-result:
		t.Fatalf("could not hold the library lock: %v", err)
	}
	released := false
	unlock := func() {
		t.Helper()
		if !released {
			released = true
			close(release)
			if err := <-result; err != nil {
				t.Fatal(err)
			}
		}
	}
	t.Cleanup(unlock)
	return unlock
}

func clickLibraryControl(t *testing.T, view *ui.Tester, label string) {
	t.Helper()
	if err := view.Click(label); err != nil {
		t.Fatal(err)
	}
}

func TestPinWaitsForDurableSaveWhileToolbarRemainsUsable(t *testing.T) {
	headlessSynctest(t, testPinWhileLocked)
}

func testPinWhileLocked(t *testing.T) {
	b, receive := newLibrarySaveTestBrowser(t, library{})
	unlock := holdLibraryTestLock(t, b.libraryPath)
	view := ui.NewTester(b.draw, 1260, 850)
	clickLibraryControl(t, view, "☆ 登録")
	synctest.Wait()
	if b.librarySaves.pending != 1 || !view.HasText("保存を待っています") ||
		view.HasText("を登録しました") || len(b.data.Pins) != 0 {
		t.Fatalf("an uncommitted registration was exposed as saved: %v", view.Texts())
	}
	clickLibraryControl(t, view, "登録・履歴")
	if b.showLibrary {
		t.Fatal("the sidebar toggle could not run while the library lock was held")
	}
	if data, err := loadLibrary(b.libraryPath); err != nil || len(data.Pins) != 0 {
		t.Fatalf("the blocked transaction changed the file: %+v (%v)", data, err)
	}
	unlock()
	receive()
	view.Frame()
	if b.librarySaves.pending != 0 || !view.HasText("動画を登録しました") || !view.HasText("★ 登録済み") || b.showLibrary {
		t.Fatalf("the successful write was not presented: %v", view.Texts())
	}
	if data, err := loadLibrary(b.libraryPath); err != nil || len(data.Pins) != 1 || data.Pins[0].URL != b.current() ||
		!slices.Equal(b.data.Pins, data.Pins) {
		t.Fatalf("the saved result differed from the file: %+v (%v)", data, err)
	}
}

func TestPinQueueRetriesFailureAndRereadsBeforeApplyingRapidEdits(t *testing.T) {
	b, receive := newLibrarySaveTestBrowser(t, library{})
	const corrupt = "{"
	if err := os.WriteFile(b.libraryPath, []byte(corrupt), 0600); err != nil {
		t.Fatal(err)
	}
	view := ui.NewTester(b.draw, 1260, 850)
	clickLibraryControl(t, view, "☆ 登録")
	first := b.current()
	b.navigation[0] = routeFor(home + "watch/sm10")
	view.Frame()
	clickLibraryControl(t, view, "☆ 登録")
	b.updatePinTitle(first, "最初の登録のタイトル")
	receive()
	view.Frame()
	if !b.librarySaves.failed || b.librarySaves.pending != 3 || b.requestLibraryClose() ||
		len(b.data.Pins) != 0 || view.HasText("を登録しました") {
		t.Fatalf("failed edits were discarded or acknowledged: %v", view.Texts())
	}
	if data, err := os.ReadFile(b.libraryPath); err != nil || string(data) != corrupt {
		t.Fatalf("retryable failure overwrote the malformed original: %q (%v)", data, err)
	}
	external, _ := makeEntry(home+"watch/sm11", "別のプロセス")
	if err := saveLibrary(b.libraryPath, library{Pins: []entry{external}}); err != nil {
		t.Fatal(err)
	}
	clickLibraryControl(t, view, "保存を再試行")
	for range 3 {
		receive()
	}
	firstEntry, _ := makeEntry(first, "最初の登録のタイトル")
	secondEntry, _ := makeEntry(b.current(), b.currentTitle())
	want := []entry{secondEntry, firstEntry, external}
	got, err := loadLibrary(b.libraryPath)
	if err != nil || !slices.Equal(got.Pins, want) || !slices.Equal(b.data.Pins, want) ||
		b.librarySaves.pending != 0 || b.librarySaves.failed {
		t.Fatalf("retry did not preserve accepted order and external data: %+v (%v)", got.Pins, err)
	}
}

func TestAsyncPinUndoRereadsAndPreservesTheOriginalPosition(t *testing.T) {
	a, _ := makeEntry(home+"watch/sm1", "A")
	middle, _ := makeEntry(home+"watch/sm2", "B")
	c, _ := makeEntry(home+"watch/sm3", "C")
	b, receive := newLibrarySaveTestBrowser(t, library{Pins: []entry{a, middle, c}})
	view := ui.NewTester(b.draw, 1260, 850)
	clickLibraryControl(t, view, libraryDeleteLabel(middle, false))
	if b.undoRemoval != nil || b.librarySaves.pending != 1 {
		t.Fatal("undo was available before the removal was durable")
	}
	receive()
	external, _ := makeEntry(home+"watch/sm4", "別のプロセス")
	if _, _, err := persistLibraryEdits(b.libraryPath, nil, func(data *library) bool {
		data.Pins = putFirst(data.Pins, external, 500)
		return true
	}); err != nil {
		t.Fatal(err)
	}
	view.Frame()
	clickLibraryControl(t, view, "元に戻す")
	b.undoLibraryRemoval()
	if b.undoPending == nil || b.librarySaves.pending != 1 {
		t.Fatal("a second undo was accepted before the first finished")
	}
	receive()
	got, err := loadLibrary(b.libraryPath)
	if err != nil || !slices.Equal(got.Pins, []entry{external, a, middle, c}) ||
		!slices.Equal(b.data.Pins, got.Pins) || b.undoRemoval != nil || b.undoPending != nil {
		t.Fatalf("undo did not retain placement and an intervening write: %+v (%v)", got.Pins, err)
	}
}

func TestLibraryCloseWaitsForPinAndFinalPlaybackProgress(t *testing.T) {
	b, receive := newLibrarySaveTestBrowser(t, library{})
	p := &playerWindow{}
	b.player = p
	r := routeFor(b.current())
	b.recordVideo(p, r.link, "fixture")
	receive()
	p.recordWebSnapshot([]any{r.target, r.key, 30.0, true, 123.0, false}, r)
	unlock := holdLibraryTestLock(t, b.libraryPath)
	b.pinCurrent()
	if b.requestLibraryClose() || b.libraryCloseReady || b.librarySaves.pending != 2 {
		t.Fatal("closing did not wait for both the pin and final progress")
	}
	b.pinCurrent()
	if b.librarySaves.pending != 2 {
		t.Fatal("the closing app accepted another edit")
	}
	unlock()
	receive()
	if b.libraryCloseReady || b.librarySaves.pending != 1 {
		t.Fatal("the app allowed close before the final transaction")
	}
	receive()
	got, err := loadLibrary(b.libraryPath)
	if err != nil || len(got.Pins) != 1 || len(got.History) != 1 ||
		!got.History[0].PositionKnown || got.History[0].PositionSeconds != 30 ||
		!b.libraryCloseReady || !b.requestLibraryClose() {
		t.Fatalf("the close did not settle both transactions: %+v (%v)", got, err)
	}
}

func TestLibraryCloseTimeoutLeavesAcceptedEditAvailable(t *testing.T) {
	b, receive := newLibrarySaveTestBrowser(t, library{})
	b.pinCurrent()
	if b.requestLibraryClose() {
		t.Fatal("closing succeeded while the edit was outstanding")
	}
	b.librarySaves.closeBy = time.Now().Add(-time.Second)
	b.finishLibraryClose(b.librarySaves)
	if b.libraryCloseReady || b.librarySaves.pending != 1 || !b.librarySaves.closeBy.IsZero() {
		t.Fatal("timing out discarded the edit or closed the app")
	}
	receive()
	got, err := loadLibrary(b.libraryPath)
	if err != nil || len(got.Pins) != 1 || b.libraryCloseReady || !b.requestLibraryClose() {
		t.Fatalf("a timed-out close did not allow saving then closing: %+v (%v)", got, err)
	}
}

func TestQueuedHistoryRecordingChoicePrecedesFollowingProgress(t *testing.T) {
	b, receive := newLibrarySaveTestBrowser(t, library{})
	p := &playerWindow{}
	b.player = p
	r := routeFor(b.current())
	b.recordVideo(p, r.link, "fixture")
	b.setHistoryRecording(false)
	p.recordWebSnapshot([]any{r.target, r.key, 30.0, true, 123.0, false}, r)
	b.recordPlaybackProgress(p, time.Now(), true)
	for range 3 {
		receive()
	}
	got, err := loadLibrary(b.libraryPath)
	if err != nil || len(got.History) != 1 || got.History[0].PositionKnown ||
		!b.historyDisabled || b.historySettingPending {
		t.Fatalf("progress ran before the queued privacy setting: %+v (%v)", got.History, err)
	}
}

func TestPlayerSwitchKeepsOutgoingProgressWhenSaveQueueIsFull(t *testing.T) {
	for _, test := range []struct {
		name        string
		from, to    playbackMode
		different   bool
		reserveUsed bool
	}{
		{name: "different video in the same mode", from: webPlayback, to: webPlayback, different: true},
		{name: "same video in another mode", from: nativePlayback, to: webPlayback},
		{name: "switch waits when the final slot is already in use", from: webPlayback, to: nativePlayback, reserveUsed: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			b, receive := newLibrarySaveTestBrowser(t, library{})
			old := routeFor(b.current())
			next := old
			if test.different {
				next = routeFor(home + "watch/sm10")
			}
			p := &playerWindow{target: old.target, mode: test.from}
			b.player = p
			if test.from == nativePlayback {
				stream, err := ui.NewVideoPlayer(danmakuTestVideo{image.NewRGBA(image.Rect(0, 0, 40, 30))})
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(stream.Close)
				stream.Pause()
				stream.Seek(30 * time.Second)
				view := ui.NewTester(func(c *ui.Context) { ui.Video(c, stream).Fill() }, 640, 400)
				view.Frame()
				p.native = &nativePlayer{stream: stream}
			} else {
				p.recordWebSnapshot([]any{old.target, old.key, 30.0, true, 123.0, false}, old)
			}
			b.recordVideo(p, old.link, "outgoing video")
			if p.native != nil {
				p.native.recorded = true
			}
			receive()
			if b.data.History[0].PositionKnown {
				t.Fatal("the outgoing sample was already on disk")
			}
			unlock := holdLibraryTestLock(t, b.libraryPath)
			for range librarySaveQueueCapacity {
				if !b.mutateLibrary(func(*library) bool { return false }, nil) {
					t.Fatal("failed to fill the normal queue")
				}
			}
			if b.mutateLibrary(func(*library) bool { return false }, nil) {
				t.Fatal("a normal edit took the final progress slot")
			}
			wantPosition := 30.0
			if test.reserveUsed {
				if !b.flushPlayerProgress(p) {
					t.Fatal("failed to occupy the final progress slot")
				}
				wantPosition = 45
				p.recordWebSnapshot([]any{old.target, old.key, wantPosition, true, 123.0, false}, old)
			}
			switches := 0
			b.playbackRequest++
			open := func() {
				switches++
				if test.from == test.to {
					p.resumeHistory(next.link)
					p.target = next.target
				} else {
					b.player = &playerWindow{mode: test.to, target: next.target}
				}
			}
			b.openPlayerAfterProgress(b.playbackRequest, next, test.to, open)
			if test.reserveUsed {
				if switches != 0 || b.player != p || b.player.target != old.target ||
					!strings.Contains(b.status, "保存後に切り替えを再試行") || p.progressSaveNotice != b.status {
					t.Fatal("full final-slot queue let the player discard its current state")
				}
			} else if switches != 1 || b.player.target != next.target || b.player.mode != test.to {
				t.Fatal("switch did not use the reserved slot")
			}
			if b.librarySaves.pending != librarySaveQueueCapacity+1 {
				t.Fatal("the final playback sample was not retained by the queue")
			}
			unlock()
			for range librarySaveQueueCapacity + 1 {
				receive()
			}
			if test.reserveUsed {
				b.openPlayerAfterProgress(b.playbackRequest, next, test.to, open)
				if switches != 1 || p.progressSaveNotice != "" {
					t.Fatal("playback could not switch after the queue drained")
				}
				receive()
			}
			got, err := loadLibrary(b.libraryPath)
			if err != nil || len(got.History) != 1 || got.History[0].URL != old.link ||
				!got.History[0].PositionKnown || got.History[0].PositionSeconds != wantPosition {
				t.Fatalf("the outgoing position was lost: %+v (%v)", got.History, err)
			}
		})
	}
}

func TestInitialNativeHistoryIsRetriedAfterTheQueueFrees(t *testing.T) {
	headlessSynctest(t, func(t *testing.T) { testNativeHistoryRetry(t, false) })
}

func TestInitialNativeHistoryRequiresRetryAfterLockTimeout(t *testing.T) {
	headlessSynctest(t, func(t *testing.T) { testNativeHistoryRetry(t, true) })
}

func testNativeHistoryRetry(t *testing.T, expireLockWait bool) {
	b, receive := newLibrarySaveTestBrowser(t, library{})
	stream, err := ui.NewVideoPlayer(danmakuTestVideo{image.NewRGBA(image.Rect(0, 0, 40, 30))})
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	stream.Pause()
	stream.Seek(13 * time.Second)
	n := &nativePlayer{stream: stream}
	p := &playerWindow{target: b.current(), mode: nativePlayback, native: n}
	b.player = p
	unlock := holdLibraryTestLock(t, b.libraryPath)
	for range librarySaveQueueCapacity {
		if !b.mutateLibrary(func(*library) bool { return false }, nil) {
			t.Fatal("could not fill the queue")
		}
	}
	// Let the worker reach the real lock before drawing. The frame's CPU
	// cost under -race must not decide whether the first write times out.
	synctest.Wait()
	view := ui.NewTester(func(c *ui.Context) { b.drawPlayer(p, c) }, 1000, 750)
	view.Frame()
	if !stream.Ready() || n.recorded || p.queuedHistoryVisit != nil || b.requestLibraryClose() {
		t.Fatal("the full queue marked an unrecorded visit as recorded or allowed closing")
	}
	s := b.librarySaves
	if expireLockWait {
		start := time.Now()
		receive()
		if elapsed := time.Since(start); elapsed != time.Second || !s.failed || s.pending != librarySaveQueueCapacity {
			t.Fatalf("lock timeout after %v: failed=%v, pending=%d", elapsed, s.failed, s.pending)
		}
		view.Frame()
		if n.recorded || p.queuedHistoryVisit != nil || b.requestLibraryClose() {
			t.Fatal("a failed write freed a slot or allowed closing")
		}
	}
	unlock()
	if expireLockWait {
		s.retry()
	}
	receive()
	if s.failed || s.pending != librarySaveQueueCapacity-1 {
		t.Fatalf("first write did not free one slot: failed=%v, pending=%d", s.failed, s.pending)
	}
	view.Frame()
	if !n.recorded || p.queuedHistoryVisit == nil {
		t.Fatal("the native view did not retry after a queue slot became available")
	}
	if b.requestLibraryClose() {
		t.Fatal("close did not wait for history and the final sample")
	}
	for range librarySaveQueueCapacity + 1 {
		receive()
	}
	result, err := loadLibrary(b.libraryPath)
	if err != nil || len(result.History) != 1 || !result.History[0].PositionKnown ||
		result.History[0].PositionSeconds != stream.Position().Seconds() || !b.libraryCloseReady {
		t.Fatalf("retry or close lost the outgoing native visit: %+v (%v)", result, err)
	}
}

func TestLibraryCloseFlushesHistoryAfterPendingUndo(t *testing.T) {
	b, receive := newLibrarySaveTestBrowser(t, library{})
	r := routeFor(b.current())
	p := &playerWindow{target: r.target, mode: webPlayback}
	b.player = p
	b.recordVideo(p, r.link, "fixture")
	receive()
	p.recordWebSnapshot([]any{r.target, r.key, 10.0, true, 123.0, false}, r)
	b.recordPlaybackProgress(p, time.Now(), true)
	receive()
	b.history = true
	b.remove(b.data.History[0])
	receive()
	if len(b.data.History) != 0 || !p.historySuppressed[r.link] {
		t.Fatal("fixture deletion did not suppress further writes")
	}
	p.recordWebSnapshot([]any{r.target, r.key, 43.0, true, 123.0, false}, r)
	unlock := holdLibraryTestLock(t, b.libraryPath)
	b.undoLibraryRemoval()
	if b.requestLibraryClose() || b.librarySaves.pending != 2 || b.undoPending == nil {
		t.Fatal("close did not queue the final sample after the undo")
	}
	unlock()
	receive()
	if b.libraryCloseReady {
		t.Fatal("close was allowed before updating restored history")
	}
	receive()
	result, err := loadLibrary(b.libraryPath)
	if err != nil || len(result.History) != 1 || result.History[0].PositionSeconds != 43 ||
		!result.History[0].PositionKnown || !b.libraryCloseReady || p.historySuppressed[r.link] {
		t.Fatalf("undo and close did not save the final position: %+v (%v)", result, err)
	}
}

func TestWebViewNavigationRetainsOutgoingProgressWithAFullQueue(t *testing.T) {
	for _, reserveUsed := range []bool{false, true} {
		name := "normal queue full"
		if reserveUsed {
			name = "final progress slot occupied"
		}
		t.Run(name, func(t *testing.T) {
			b, receive := newLibrarySaveTestBrowser(t, library{})
			b.playMode = webPlayback
			old := routeFor(b.current())
			next := routeFor(home + "watch/sm10")
			p := &playerWindow{target: old.target, webVideo: old.link, mode: webPlayback}
			b.player = p
			b.recordVideo(p, old.link, "outgoing")
			receive()
			p.recordWebSnapshot([]any{old.target, old.key, 30.0, true, 123.0, false}, old)
			unlock := holdLibraryTestLock(t, b.libraryPath)
			for range librarySaveQueueCapacity {
				if !b.mutateLibrary(func(*library) bool { return false }, nil) {
					t.Fatal("could not fill the normal queue")
				}
			}
			want := 30.0
			if reserveUsed {
				if !b.queueWebNavigationProgress(p) {
					t.Fatal("could not occupy the final progress slot")
				}
				want = 45
				p.recordWebSnapshot([]any{old.target, old.key, want, true, 123.0, false}, old)
			}
			event := &mygo.NavigateEvent{URL: next.target, UserInitiated: true}
			b.handlePlayerWebNavigation(p, event)
			if event.DefaultPrevented() != reserveUsed || b.librarySaves.pending != librarySaveQueueCapacity+1 {
				t.Fatal("WebView navigation did not honor final sample acceptance")
			}
			if reserveUsed && (p.playedWatch.link != old.link || p.playedPosition.seconds != want || p.progressSaveNotice == "") {
				t.Fatal("a blocked navigation lost the verified position or retry notice")
			}
			if !reserveUsed {
				p.document.begin()
				redirect := &mygo.NavigateEvent{URL: next.target}
				b.handlePlayerWebNavigation(p, redirect)
				if redirect.DefaultPrevented() || b.librarySaves.pending != librarySaveQueueCapacity+1 {
					t.Fatal("redirect used a second final progress slot")
				}
				p.document.commit(next.target)
				p.finishWebLoad(next.target)
				p.visitWebVideo(next.link)
			}
			unlock()
			for range librarySaveQueueCapacity + 1 {
				receive()
			}
			if reserveUsed {
				event = &mygo.NavigateEvent{URL: next.target, UserInitiated: true}
				b.handlePlayerWebNavigation(p, event)
				if event.DefaultPrevented() || p.progressSaveNotice != "" {
					t.Fatal("navigation could not resume once the queue drained")
				}
				p.document.commit(next.target)
				p.finishWebLoad(next.target)
				p.visitWebVideo(next.link)
				receive()
			}
			got, err := loadLibrary(b.libraryPath)
			if err != nil || len(got.History) != 1 || got.History[0].URL != old.link ||
				!got.History[0].PositionKnown || got.History[0].PositionSeconds != want {
				t.Fatalf("WebView navigation lost the outgoing playback position: %+v (%v)", got.History, err)
			}
		})
	}
}
