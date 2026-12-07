package main

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestCommentFollowOffKeepsViewportDuringClockAndRedraw(t *testing.T) {
	n := &nativePlayer{selectedComment: -1}
	for i := range 200 {
		n.allComments = append(n.allComments, timedComment{Body: fmt.Sprintf("row %d", i), VposMs: int64(i) * 1000})
	}
	n.applyCommentNG(nil)
	b := &browser{playbackPath: filepath.Join(t.TempDir(), "playback.json")}
	at := ui.NewSignal(30 * time.Second)
	current := ui.NewSignal(n)
	view := ui.NewTester(func() {
		ui.DynamicOn(current.Get, func(player *nativePlayer) { b.drawNativeCommentsAt(player, at.Get) })
	}, 400, 320)
	first, last := n.commentList.Visible()
	if first != 30 {
		t.Fatalf("follow did not start: %d", first)
	}
	if err := view.Click("追従を停止"); err != nil {
		t.Fatal(err)
	}
	if _, ok := view.AccessNamed("現在のコメント"); ok {
		t.Fatal("follow off kept the playback-linked highlight")
	}
	for _, next := range []time.Duration{at.Peek(), 31 * time.Second, 90 * time.Second, 5 * time.Second} {
		at.Set(next)
		view.Frame()
		got, end := n.commentList.Visible()
		if got != first || end != last {
			t.Fatalf("off moved viewport at %s: %d..%d -> %d..%d", at.Peek(), first, last, got, end)
		}
		if _, ok := view.AccessNamed("現在のコメント"); ok {
			t.Fatal("clock restored the playback-linked highlight while off")
		}
		if !n.follow.manual {
			t.Fatal("clock reenabled follow")
		}
	}
	view.Scroll(ui.Point{X: 250, Y: 180}, 0, 120)
	first, last = n.commentList.Visible()
	at.Set(120 * time.Second)
	view.Frame()
	if got, end := n.commentList.Visible(); got != first || end != last {
		t.Fatalf("clock interrupted manual scroll: %d..%d -> %d..%d", first, last, got, end)
	}
	n.applyCommentNG(nil) // metadata/NG rebuild must preserve manual mode.
	view.Frame()
	if got, _ := n.commentList.Visible(); got != first {
		t.Fatalf("rebuild resumed follow: %d -> %d", first, got)
	}
	if err := view.Click("再生位置に追従"); err != nil {
		t.Fatal(err)
	}
	if _, ok := view.AccessNamed("現在のコメント"); !ok {
		t.Fatal("explicit resume did not restore playback highlight")
	}
	if prefs, err := loadNativeDisplay(b.nativeDisplayPath()); err != nil || prefs.StopCommentFollow {
		t.Fatalf("explicit resume did not save ON: %+v, %v", prefs, err)
	}
	if got, _ := n.commentList.Visible(); got != 120 {
		t.Fatalf("explicit resume did not follow: %d", got)
	}
}

func TestCommentFollowOffSurvivesQualitySourceReplacement(t *testing.T) {
	b := &browser{}
	n := &nativePlayer{selectedComment: -1, recorded: true}
	for i := range 100 {
		n.allComments = append(n.allComments, timedComment{Body: fmt.Sprintf("row %d", i), VposMs: int64(i) * 1000})
	}
	n.applyCommentNG(nil)
	at := ui.NewSignal(30 * time.Second)
	current := ui.NewSignal(n)
	view := ui.NewTester(func() {
		ui.DynamicOn(current.Get, func(player *nativePlayer) { b.drawNativeCommentsAt(player, at.Get) })
	}, 400, 320)
	if err := view.Click("追従を停止"); err != nil {
		t.Fatal(err)
	}
	state := b.captureNativeQuality(n, routeFor(home+"watch/sm9"))
	next := newNativeAttempt(routeFor(home+"watch/sm9"), at.Peek(), false, func() {})
	state.apply(next)
	next.allComments = n.allComments
	next.applyCommentNG(nil)
	if !next.follow.manual {
		t.Fatal("quality replacement reenabled disabled follow")
	}
	n = next
	current.Set(next)
	view.Frame()
	first, _ := n.commentList.Visible()
	at.Set(80 * time.Second)
	view.Frame()
	if got, _ := n.commentList.Visible(); got != first {
		t.Fatalf("replacement followed clock with follow off: %d -> %d", first, got)
	}
}

func TestExplicitCommentFollowOffAppliesToNextVideo(t *testing.T) {
	b := &browser{playbackPath: filepath.Join(t.TempDir(), "playback.json")}
	n := &nativePlayer{allComments: []timedComment{{Body: "first", VposMs: 1000}}}
	n.applyCommentNG(nil)
	view := ui.NewTester(func() { b.drawNativeComments(n, 2*time.Second) }, 400, 320)
	if err := view.Click("追従を停止"); err != nil {
		t.Fatal(err)
	}
	prefs, err := loadNativeDisplay(b.nativeDisplayPath())
	if err != nil {
		t.Fatal(err)
	}
	restarted := &browser{nativeDisplay: prefs}
	next := newNativeAttempt(routeFor(home+"watch/sm10"), 0, false, func() {})
	restarted.applyNativeDisplay(next, false)
	if !next.follow.manual {
		t.Fatal("opening next video reset explicit follow off")
	}
}
