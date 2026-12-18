package main

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/sh4869221b/niconico-mygo-shared/mygo/ui"
)

// Drive both window contents on one browser. As in TestBrowseLongListNavigation,
// closed suppresses the network loader. The player uses a local video clock.
func TestSearchAndPanelChangesKeepPlaybackAndDanmakuRunning(t *testing.T) {
	stream, err := testNativePlaybackStream()
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	rows := []timedComment{
		{Body: "最初", Commands: []string{"ue"}},
		{Body: "検索中", VposMs: 250, Commands: []string{"ue"}},
		{Body: "一覧を閉じた後", VposMs: 750, Commands: []string{"ue"}},
	}
	n := &nativePlayer{
		stream: stream, recorded: true, displayPending: true,
		stagedComments: &nativeCommentData{rows: rows, cues: makeDanmakuCues(rows)},
		tags:           []string{"音楽"}, tagNotice: "タグはありません。",
	}
	p := &playerWindow{native: n, mode: nativePlayback, target: home + "watch/sm9"}
	b := &browser{player: p, index: -1, closed: true, closeHelpAcknowledged: true,
		playbackPath:  filepath.Join(t.TempDir(), "playback.json"),
		nativeDisplay: nativeDisplayPreferences{Danmaku: "show"}}
	b.navigate(home)
	mainView := ui.NewTester(b.draw, 1260, 850)
	player := ui.NewTester(func(c *ui.Context) { b.drawPlayer(p, c) }, 1060, 700)
	checkPlaying := func(wantActive int) {
		t.Helper()
		if b.player != p || p.native != n || n.stream != stream || !stream.Playing() {
			t.Fatal("navigation or a layout change replaced or stopped playback")
		}
		if got := len(n.danmaku.active); got != wantActive {
			t.Fatalf("at %v got %d active comments, want %d", stream.Position(), got, wantActive)
		}
	}
	checkPlaying(1)
	player.SetWindowActive(false)
	mainView.Key(ui.Ctrl, ui.KeyL)
	mainView.Type("初音ミク")
	mainView.Key(0, ui.KeyEnter)
	if r := b.navigation[b.index]; r.kind != screenSearch || r.key != "初音ミク" {
		t.Fatalf("search during playback opened %+v", r)
	}
	player.Advance(500 * time.Millisecond)
	player.Frame()
	checkPlaying(2)

	mainView.SetWindowActive(false)
	player.SetWindowActive(true)
	for _, label := range []string{"概要欄を表示", "追従を停止", "コメント一覧"} {
		if err := player.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	if _, visible := player.Access("コメント一覧の行"); visible {
		t.Fatal("comment list remained open")
	}
	player.Advance(500 * time.Millisecond)
	player.Frame()
	checkPlaying(3)
	if err := player.Click("コメント一覧"); err != nil {
		t.Fatal(err)
	}
	for _, width := range []int{760, 1060} {
		player.SetSize(width, 700)
		for _, label := range []string{"概要欄", "コメント一覧の行", "再生位置に追従"} {
			if item, ok := player.Access(label); !ok || item.Offscreen {
				t.Fatalf("%s missing at width %d", label, width)
			}
		}
		checkPlaying(3)
	}
	want := nativeDisplayPreferences{Danmaku: "show", ShowOverview: true, StopCommentFollow: true}
	if saved, err := loadNativeDisplay(b.nativeDisplayPath()); err != nil || saved != want {
		t.Fatalf("display preferences after resizing: %+v, %v", saved, err)
	}
	if err := player.Click("タグ検索 音楽"); err != nil {
		t.Fatal(err)
	}
	player.SetWindowActive(false)
	mainView.SetWindowActive(true)
	if r := b.navigation[b.index]; r.key != "音楽" || !b.searchInput.byTag {
		t.Fatalf("player tag did not open in the main view: %+v", r)
	}
	mainView.Key(ui.Alt, ui.KeyLeft)
	mainView.Key(ui.Ctrl, ui.KeyL)
	if input, ok := mainView.Access("キーワード、タグ、動画IDまたはURL"); !ok || !input.Focused || input.Value != "初音ミク" {
		t.Fatalf("original keyword unavailable after Back: %+v", input)
	}
	checkPlaying(3)
}
