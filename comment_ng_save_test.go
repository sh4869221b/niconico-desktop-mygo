package main

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/sh4869221b/niconico-mygo-shared/mygo/ui"
)

func TestNGMenuDoesNotWaitForStorageAndCommitsEditsInOrder(t *testing.T) {
	// Rendering the menu under -race can itself take longer than the
	// production lock deadline. Keep the real file lock and UI, but let
	// the test control how much time passes between user actions.
	headlessSynctest(t, testNGMenuCommitOrder)
}

func testNGMenuCommitOrder(t *testing.T) {
	path := filepath.Join(t.TempDir(), "comment-ng.json")
	author, other := commentAuthor{ID: "123"}, commentAuthor{ID: "456"}
	b := &browser{commentNG: commentNG{path: path}}
	results, receive := startNGSaveTest(t, b)
	external := commentNG{path: path}
	if err := external.change(other, true); err != nil {
		t.Fatal(err)
	}
	stream, err := testNativePlaybackStream()
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	n := &nativePlayer{stream: stream, recorded: true, showComments: true, allComments: []timedComment{
		{Body: "Block this author", VposMs: 1000, author: author},
		{Body: "Visible comment", VposMs: 2000},
		{Body: "Other author", VposMs: 3000, author: other},
	}}
	n.allCues = makeDanmakuCues(n.allComments)
	n.applyCommentNG(nil)
	p := &playerWindow{native: n, title: "Fixture"}
	b.player = p
	view := ui.NewTester(func(c *ui.Context) { b.drawPlayer(p, c) }, 960, 560)

	unlock := holdLibraryTestLock(t, path)
	defer unlock()
	chooseFixtureNG(t, view, "Block this author")
	synctest.Wait()
	if !b.commentNGSaves.running || b.commentNG.blocked[author] || !view.HasText("NG設定を保存しています") {
		t.Fatal("the menu did not return while the save was pending")
	}
	time.Sleep(100 * time.Millisecond)
	view.Advance(100 * time.Millisecond)
	if len(n.danmaku.Active) == 0 || b.commentNG.blocked[author] {
		t.Fatal("overlay did not render the unchanged cues while the save was blocked")
	}
	if err := view.Click("一時停止"); err != nil || stream.Playing() {
		t.Fatalf("playback input waited for the NG save: %v", err)
	}
	// Queue a later removal from another view. The old player then closes
	// before either save can acquire the file lock.
	b.submitCommentNGEdit(&b.settingsNG, commentNGEdit{author, false})
	if b.requestCommentNGClose() || len(b.commentNGSaves.pending) != 1 {
		t.Fatal("a window could close before accepted NG edits drained")
	}
	newPlayer := &nativePlayer{allComments: slices.Clone(n.allComments)}
	newPlayer.applyCommentNG(nil)
	b.player = &playerWindow{native: newPlayer}
	synctest.Wait()
	if len(results) != 0 {
		t.Fatal("save completed while the file lock was held")
	}
	unlock()

	receive()
	if !b.commentNG.blocked[author] || !b.commentNG.blocked[other] ||
		!slices.Equal(newPlayer.commentRows, []int{1}) || newPlayer.focusCommentList || !slices.Equal(n.commentRows, []int{0, 1, 2}) {
		t.Fatal("first commit lost an external edit or changed the closed player's state")
	}
	receive()
	saved, err := loadCommentNG(path)
	if err != nil || saved.blocked[author] || !saved.blocked[other] ||
		!slices.Equal(newPlayer.commentRows, []int{0, 1}) || !b.requestCommentNGClose() {
		t.Fatalf("second commit did not remove only its target or finish close: %v", err)
	}
	settings := ui.NewTester(func(c *ui.Context) { b.drawCommentNG(c, &b.settingsNG) }, 600, 320)
	if !settings.HasText("ユーザーID 456") || settings.HasText("ユーザーID 123") {
		t.Fatal("settings view did not use the committed NG state")
	}
}

func TestNGSaveLockDeadlineCancelsCloseWithoutCommitting(t *testing.T) {
	path := filepath.Join(t.TempDir(), "comment-ng.json")
	headlessSynctest(t, func(t *testing.T) {
		b := &browser{commentNG: commentNG{path: path}}
		_, receive := startNGSaveTest(t, b)
		unlock := holdLibraryTestLock(t, path)
		defer unlock()
		author := commentAuthor{ID: "123"}
		start := time.Now()
		b.submitCommentNGEdit(&b.settingsNG, commentNGEdit{author, true})
		if b.requestCommentNGClose() {
			t.Fatal("accepted edit must delay closing")
		}
		receive()
		if elapsed := time.Since(start); elapsed != time.Second {
			t.Fatalf("lock deadline changed: %v", elapsed)
		}
		if b.commentNGSaves.running || b.commentNGSaves.closing || b.saveCloseNotice == "" || b.commentNG.blocked[author] {
			t.Fatal("a timed out edit committed or continued closing")
		}
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("timed out edit touched the NG document: %v", err)
		}
		unlock()
		b.submitCommentNGEdit(&b.settingsNG, commentNGEdit{author, true})
		receive()
		saved, err := loadCommentNG(path)
		if err != nil || !saved.blocked[author] || !b.commentNG.blocked[author] || !b.requestCommentNGClose() {
			t.Fatalf("retry did not commit after the lock was released: %v", err)
		}
	})
}

func TestAsyncNGSaveFailureLeavesRowsAndAllowsExplicitRetry(t *testing.T) {
	path := filepath.Join(t.TempDir(), "comment-ng.json")
	if err := os.WriteFile(path, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	stream, err := testNativePlaybackStream()
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	author := commentAuthor{ID: "123"}
	n := &nativePlayer{stream: stream, recorded: true, allComments: []timedComment{
		{Body: "Block this author", VposMs: 1000, author: author},
		{Body: "Next comment", VposMs: 2000},
	}}
	n.applyCommentNG(nil)
	p := &playerWindow{native: n}
	b := &browser{commentNG: commentNG{path: path}, player: p}
	_, receive := startNGSaveTest(t, b)
	view := ui.NewTester(func(c *ui.Context) { b.drawPlayer(p, c) }, 960, 560)
	chooseFixtureNG(t, view, "Block this author")
	receive()
	view.Frame()
	if !view.HasText("NG設定を保存できませんでした") || b.commentNG.blocked[author] || len(n.commentRows) != 2 {
		t.Fatal("failure appeared as a committed edit")
	}
	if err := os.WriteFile(path, []byte("[]"), 0600); err != nil {
		t.Fatal(err)
	}
	chooseFixtureNG(t, view, "Block this author")
	receive()
	view.Frame()
	if !b.commentNG.blocked[author] || !slices.Equal(n.commentRows, []int{1}) ||
		!view.HasText("NGに登録しました") || !view.Focused("コメント一覧の行") {
		t.Fatal("retry did not update the real list and focus its next row")
	}
}

func TestNGSaveFailureCancelsDeferredCloseWhileOtherEditsDrain(t *testing.T) {
	path := filepath.Join(t.TempDir(), "comment-ng.json")
	if err := os.WriteFile(path, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	b := &browser{commentNG: commentNG{path: path}}
	queue := make(chan func(), 1)
	b.startCommentNGSaves(func(fn func()) { queue <- fn })
	takeResult := func() func() {
		t.Helper()
		select {
		case fn := <-queue:
			return fn
		case <-time.After(5 * time.Second):
			t.Fatal("no comment NG save result")
			return nil
		}
	}
	first, second := commentAuthor{ID: "123"}, commentAuthor{ID: "456"}
	b.submitCommentNGEdit(&b.settingsNG, commentNGEdit{first, true})
	b.submitCommentNGEdit(&b.settingsNG, commentNGEdit{second, true})
	if b.requestCommentNGClose() {
		t.Fatal("accepted edits should postpone closing")
	}
	failed := takeResult()
	// Repair the file after the first worker failed and before its UI
	// completion dispatches the second worker.
	if err := os.WriteFile(path, []byte("[]"), 0600); err != nil {
		t.Fatal(err)
	}
	failed()
	if b.commentNGSaves.closing || b.saveCloseNotice == "" || !b.commentNGSaves.running {
		t.Fatal("failure did not cancel automatic close and leave the remaining edits running")
	}
	warning := b.saveCloseNotice
	takeResult()()
	if b.commentNGSaves.closing || b.saveCloseNotice != warning || b.commentNG.blocked[first] || !b.commentNG.blocked[second] {
		t.Fatal("a later success hid the earlier failure or did not drain its edit")
	}
	if !b.requestCommentNGClose() {
		t.Fatal("a subsequent explicit close should be allowed")
	}
}

func TestAppSaveCloseKeepsWindowOpenAfterNGFailure(t *testing.T) {
	b, receiveLibrary := newLibrarySaveTestBrowser(t, library{})
	root := filepath.Dir(b.libraryPath)
	b.playbackPath = filepath.Join(root, "playback.json")
	b.commentNG.path = filepath.Join(root, "comment-ng.json")
	if err := os.WriteFile(b.commentNG.path, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	audio, ng := make(chan func(), 4), make(chan func(), 4)
	b.startNativeAudioSaves(func(fn func()) { audio <- fn })
	b.startCommentNGSaves(func(fn func()) { ng <- fn })
	b.nativeVolume = 41
	b.saveNativeAudio()
	b.pinCurrent()
	b.submitCommentNGEdit(&b.settingsNG, commentNGEdit{commentAuthor{ID: "123"}, true})
	closes := 0
	if b.requestAppSaveClose(func() { closes++ }) || b.librarySaves.pending != 1 || b.nativeAudioSaves.inFlight == nil || !b.commentNGSaves.closing {
		t.Fatal("ordinary close did not initiate all three drains")
	}
	wait := func(q <-chan func()) {
		t.Helper()
		select {
		case fn := <-q:
			fn()
		case <-time.After(5 * time.Second):
			t.Fatal("a save completion did not arrive")
		}
	}
	wait(ng)
	receiveLibrary()
	wait(audio)
	b.continueAppSaveClose()
	view := ui.NewTester(b.draw, 1000, 700)
	if closes != 0 || b.resumingSaveClose != nil || !view.HasText("NG設定を保存できなかったため、終了を中止しました。") {
		t.Fatalf("successful operations resumed a close or hid the NG failure: closes=%d status=%q", closes, b.status)
	}
}

func startNGSaveTest(t *testing.T, b *browser) (<-chan func(), func()) {
	t.Helper()
	queue := make(chan func(), maxPendingCommentNGEdits)
	b.startCommentNGSaves(func(fn func()) { queue <- fn })
	return queue, func() {
		t.Helper()
		select {
		case fn := <-queue:
			fn()
		case <-time.After(5 * time.Second):
			t.Fatal("no comment NG save result")
		}
	}
}

func chooseFixtureNG(t *testing.T, view *ui.Tester, row string) {
	t.Helper()
	if err := view.RightClick(row); err != nil {
		t.Fatal(err)
	}
	if err := view.ChooseMenuItem("このユーザーを NG"); err != nil {
		t.Fatal(err)
	}
	view.Frame()
}
