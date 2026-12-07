package main

import (
	"fmt"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"testing"
	"time"
)

func TestQualityReplacementPreservesManualCommentAnchorOnlyForSameVideo(t *testing.T) {
	b := &browser{}
	n := newNativeAttempt(routeFor(home+"watch/sm9"), 0, false, func() {})
	n.follow.manual = true
	n.selectedComment = -1
	for i := range 100 {
		n.allComments = append(n.allComments, timedComment{Body: fmt.Sprint(i), VposMs: int64(i) * 1000})
	}
	n.applyCommentNG(nil)
	attempt := ui.NewSignal(n)
	v := ui.NewTester(func() {
		ui.DynamicOn(attempt.Get, func(current *nativePlayer) { b.drawNativeComments(current, 80*time.Second) })
	}, 400, 320)
	n.commentList.ScrollTo(30, s.Start)
	v.Frame()
	first, _ := n.commentList.Visible()
	if first != 30 {
		t.Fatal(first)
	}
	state := b.captureNativeQuality(n, routeFor(home+"watch/sm9"))
	next := newNativeAttempt(routeFor(home+"watch/sm9"), 0, false, func() {})
	state.apply(next)
	next.allComments = n.allComments
	next.applyCommentNG(nil)
	n = next
	attempt.Set(next)
	v.Frame()
	if first, _ := n.commentList.Visible(); first != 30 {
		t.Fatalf("same video reset manual viewport to %d", first)
	}
	other := newNativeAttempt(routeFor(home+"watch/sm10"), 0, false, func() {})
	state.apply(other)
	other.allComments = n.allComments
	other.applyCommentNG(nil)
	n = other
	attempt.Set(other)
	v.Frame()
	if first, _ := n.commentList.Visible(); first != 0 {
		t.Fatalf("anchor leaked to unrelated video: %d", first)
	}
}

func TestQualityReplacementBeforeCommentMountRetainsPendingAnchor(t *testing.T) {
	route := routeFor(home + "watch/sm9")
	player := newNativeAttempt(route, 0, false, func() {})
	player.follow.manual = true
	anchor := &nativeCommentAnchor{position: 30000, body: "anchor"}
	player.pendingCommentAnchor = anchor
	b := &browser{}
	state := b.captureNativeQuality(player, route)
	if state.commentAnchor != anchor {
		t.Fatal("retry discarded the pending viewport before the comment list mounted")
	}
}
