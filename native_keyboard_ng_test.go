package main

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/sh4869221b/niconico-mygo-shared/mygo/ui"
)

func TestKeyboardCanNGSelectedCommentAndFocusNext(t *testing.T) {
	s, err := testNativePlaybackStream()
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.Pause()
	n := &nativePlayer{stream: s, recorded: true, allComments: []timedComment{
		{VposMs: 1000, Body: "first", author: commentAuthor{ID: "2"}},
		{VposMs: 2000, Body: "target", author: commentAuthor{ID: "2"}},
		{VposMs: 3000, Body: "next unknown"},
		{VposMs: 4000, Body: "after next", author: commentAuthor{ID: "3"}},
	}}
	n.applyCommentNG(nil)
	b := &browser{commentNG: commentNG{path: filepath.Join(t.TempDir(), "ng.json")}}
	p := &playerWindow{native: n}
	v := ui.NewTester(func(c *ui.Context) { b.drawPlayer(p, c) }, 960, 560)
	for i := 0; i < 30 && !v.Focused("コメント一覧の行"); i++ {
		v.Key(0, ui.KeyTab)
	}
	if !v.Focused("コメント一覧の行") {
		t.Fatal("list not keyboard reachable")
	}
	v.Key(0, ui.KeyHome)
	first, found := v.Access("first")
	if !found || first.Offscreen {
		t.Fatal("first comment is outside the viewport")
	}
	x := int(first.Bounds.X + first.Bounds.W - 12)
	y := int(first.Bounds.Y + first.Bounds.H/2)
	selected := v.Image().RGBAAt(x, y)
	v.Key(0, ui.KeyDown)
	if n.selectedComment != 1 {
		t.Fatalf("arrow did not select target: %d", n.selectedComment)
	}
	if unselected := v.Image().RGBAAt(x, y); unselected == selected {
		t.Fatalf("first comment's selection was obscured by the stripe: %v", unselected)
	}
	v.Key(ui.Shift, ui.KeyF10)
	if !slices.Contains(v.Menu(), commentNGScope(commentAuthor{ID: "2"})) {
		t.Fatal("keyboard menu did not disclose which videos the NG applies to")
	}
	if err := v.ChooseMenuItem("このユーザーを NG"); err != nil {
		t.Fatal(err)
	}
	if !b.commentNG.blocked[commentAuthor{ID: "2"}] || len(n.commentRows) != 2 {
		t.Fatal("did not block selected author")
	}
	if n.selectedComment != 0 || n.commentRows[n.selectedComment] != 2 || !v.Focused("コメント一覧の行") {
		t.Fatalf("did not focus the next surviving row after removing both comments: %d, rows=%v", n.selectedComment, n.commentRows)
	}
	v.Key(0, ui.KeyContextMenu)
	if err := v.ChooseMenuItem("このユーザーを NG"); err == nil {
		t.Fatal("unknown author can be blocked")
	}
}

func TestNGFocusFindsNextRowWhenEarlierRowsShareAuthor(t *testing.T) {
	a := commentAuthor{ID: "123"}
	n := &nativePlayer{allComments: []timedComment{{author: a}, {author: a}, {author: commentAuthor{ID: "456"}}, {author: commentAuthor{ID: "789"}}}, selectedComment: 1}
	n.applyCommentNG(nil)
	n.commentList.Selected = &n.selectedComment
	n.pendingNG = commentNGEdit{a, true}
	b := &browser{commentNG: commentNG{path: filepath.Join(t.TempDir(), "ng.json")}}
	b.applyPendingCommentNG(n)
	if n.selectedComment != 0 || n.commentRows[n.selectedComment] != 2 {
		t.Fatalf("skipped next surviving row: %v, selected %d", n.commentRows, n.selectedComment)
	}
}

func TestNGKeepsNextCommentVisibleAfterRemovingViewport(t *testing.T) {
	stream, err := testNativePlaybackStream()
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	stream.Pause()
	blocked := commentAuthor{ID: "123"}
	next := commentAuthor{ID: "456", Video: "sm1"}
	n := &nativePlayer{stream: stream, allComments: []timedComment{{Body: "first"}}}
	for i := range 40 {
		n.allComments = append(n.allComments, timedComment{VposMs: int64(i + 1), Body: "blocked", author: blocked})
	}
	n.allComments = append(n.allComments, timedComment{VposMs: 41, Body: "next surviving comment", author: next})
	for i := range 40 {
		n.allComments = append(n.allComments, timedComment{VposMs: int64(i + 42), Body: "later"})
	}
	n.applyCommentNG(nil)
	b := &browser{commentNG: commentNG{path: filepath.Join(t.TempDir(), "ng.json")}}
	p := &playerWindow{native: n}
	v := ui.NewTester(func(c *ui.Context) { b.drawPlayer(p, c) }, 960, 560)
	for i := 0; i < 30 && !v.Focused("コメント一覧の行"); i++ {
		v.Key(0, ui.KeyTab)
	}
	if !v.Focused("コメント一覧の行") {
		t.Fatal("list not keyboard reachable")
	}
	v.Key(0, ui.KeyHome)
	for range 40 {
		v.Key(0, ui.KeyDown)
	}
	first, _ := n.commentList.Visible()
	if n.selectedComment != 40 || first <= 1 || first > 40 {
		t.Fatalf("test requires a selected comment and viewport anchor within the blocked rows: selected=%d, first=%d", n.selectedComment, first)
	}
	v.Key(0, ui.KeyContextMenu)
	if err := v.ChooseMenuItem("このユーザーを NG"); err != nil {
		t.Fatal(err)
	}
	if !v.Focused("コメント一覧の行") || n.selectedComment != 1 {
		t.Fatalf("did not keep keyboard focus on the next survivor: selected=%d", n.selectedComment)
	}
	if item, found := v.Access("next surviving comment"); !found || item.Offscreen {
		t.Fatal("next surviving comment is offscreen")
	}
	v.Key(0, ui.KeyContextMenu)
	if !slices.Contains(v.Menu(), commentNGScope(next)) {
		t.Fatal("the second keyboard menu is not for the next surviving comment")
	}
}
