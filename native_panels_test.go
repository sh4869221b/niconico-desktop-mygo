package main

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/sh4869221b/niconico-mygo-shared/mygo/ui"
)

type testPlayerScreen struct{ full bool }

func (s *testPlayerScreen) IsFullScreen() bool   { return s.full }
func (s *testPlayerScreen) SetFullScreen(v bool) { s.full = v }

func TestFullScreenKeepsNormalPanelChoices(t *testing.T) {
	for _, hide := range []bool{false, true} {
		for _, overview := range []bool{false, true} {
			t.Run(fmt.Sprintf("hideList=%v/overview=%v", hide, overview), func(t *testing.T) {
				stream, err := testNativePlaybackStream()
				if err != nil {
					t.Fatal(err)
				}
				defer stream.Close()
				prefs := nativeDisplayPreferences{Danmaku: "show", HideComments: hide, ShowOverview: overview}
				rows := []timedComment{{Body: "開始"}, {Body: "全画面中", VposMs: 300, Commands: []string{"ue"}}}
				n := &nativePlayer{stream: stream, recorded: true, displayPending: true,
					stagedComments: &nativeCommentData{rows: rows, cues: makeDanmakuCues(rows)}}
				p := &playerWindow{native: n}
				b := &browser{player: p, playbackPath: filepath.Join(t.TempDir(), "playback.json"), nativeDisplay: prefs}
				b.saveNativeDisplay()
				screen := &testPlayerScreen{}
				v := ui.NewTester(func(c *ui.Context) { b.drawPlayerContent(p, c, screen) }, 1060, 700)
				check := func(full, comments, overview bool) {
					t.Helper()
					_, list := v.Access("コメント一覧の行")
					_, info := v.Access("概要欄")
					button, ok := v.Access("コメント一覧")
					if screen.full != full || !ok || button.Checked != comments || list != comments || info != overview {
						t.Fatalf("full=%v list=%v checked=%v overview=%v", screen.full, list, button.Checked, info)
					}
					if n.stream != stream || !stream.Playing() || !n.showComments {
						t.Fatal("panel transition affected playback or danmaku")
					}
				}
				check(false, !hide, overview)
				v.Key(0, ui.KeyF11)
				check(true, false, false)
				v.Advance(500 * time.Millisecond)
				v.Frame()
				if len(n.danmaku.Active) != 2 {
					t.Fatal("new comments did not appear while full screen")
				}
				v.Key(0, ui.KeyEscape)
				check(false, !hide, overview)
				for _, label := range []string{"全画面", "コメント一覧", "概要欄を表示", "追従を停止"} {
					if err := v.Click(label); err != nil {
						t.Fatal(err)
					}
				}
				check(true, true, true)
				// A real preference change while peeking must save only the normal layout.
				prefs.StopCommentFollow = true
				if saved, err := loadNativeDisplay(b.nativeDisplayPath()); err != nil || saved != prefs {
					t.Fatalf("temporary panel choices leaked to disk: %+v (%v)", saved, err)
				}
				v.Key(0, ui.KeyF11)
				check(false, !hide, overview)
			})
		}
	}
}

func TestFullScreenRestoresReadingPositionAndFocus(t *testing.T) {
	s, err := testNativePlaybackStream()
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.Pause()
	n := &nativePlayer{stream: s, recorded: true, showOverview: true, follow: commentFollow{manual: true}}
	for i := range 90 {
		n.allComments = append(n.allComments, timedComment{Body: fmt.Sprint(i), VposMs: int64(i) * 1000})
	}
	n.applyCommentNG(nil)
	p := &playerWindow{native: n}
	b := &browser{player: p}
	screen := &testPlayerScreen{}
	v := ui.NewTester(func(c *ui.Context) { b.drawPlayerContent(p, c, screen) }, 1060, 700)
	for _, pair := range [][2]string{{"コメント一覧の行", "コメント一覧"}, {"概要欄", "概要欄を表示"}, {"再生位置に追従", "コメント一覧"}} {
		for i := 0; i < 50 && !v.Focused(pair[0]); i++ {
			v.Key(0, ui.KeyTab)
		}
		if !v.Focused(pair[0]) {
			t.Fatalf("cannot reach %s", pair[0])
		}
		if pair[0] == "コメント一覧の行" {
			v.Key(0, ui.KeyEnd)
			v.Key(0, ui.KeyUp)
		}
		first, _ := n.commentList.Visible()
		selected := n.selectedComment
		v.Key(0, ui.KeyF11)
		if !v.Focused(pair[1]) {
			t.Fatalf("focus from %s did not move to %s", pair[0], pair[1])
		}
		v.Key(0, ui.KeyEscape)
		if !v.Focused(pair[0]) || s.Playing() {
			t.Fatalf("focus or pause lost after restoring %s", pair[0])
		}
		if got, _ := n.commentList.Visible(); got != first || n.selectedComment != selected {
			t.Fatalf("reading position %d / %d became %d / %d", first, selected, got, n.selectedComment)
		}
	}
}

func TestRestoredFullScreenDefersHiddenCommentList(t *testing.T) {
	dir := t.TempDir()
	headlessSynctest(t, func(t *testing.T) {
		b, p, n, pump, requests := nativeCommentDemandFixture(t, dir)
		b.nativeDisplay = nativeDisplayPreferences{Danmaku: "hide", ShowOverview: true}
		screen := &testPlayerScreen{full: true}
		v := ui.NewTester(func(c *ui.Context) { b.drawPlayerContent(p, c, screen) }, 1060, 700)
		pump()
		if requests() != 0 || n.commentsVisible() || n.overviewVisible() {
			t.Fatal("restoring full screen revealed or loaded hidden comments")
		}
		v.Key(0, ui.KeyEscape)
		pump()
		v.Frame()
		if requests() != 1 || len(n.commentRows) != 1 || !n.overviewVisible() {
			t.Fatal("leaving full screen did not restore visible content")
		}
		v.Key(0, ui.KeyF11)
		v.Key(0, ui.KeyF11)
		pump()
		if requests() != 1 {
			t.Fatal("re-entering full screen fetched comments again")
		}
	})
}
