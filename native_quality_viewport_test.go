package main

import (
	"fmt"
	"github.com/sh4869221b/niconico-mygo-shared/mygo/ui"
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
	v := ui.NewTester(func(c *ui.Context) { b.drawNativeComments(c, n, 80*time.Second) }, 400, 320)
	n.commentList.ScrollTo(30, ui.Start)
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
	v.Frame()
	if first, _ := n.commentList.Visible(); first != 30 {
		t.Fatalf("same video reset manual viewport to %d", first)
	}
	other := newNativeAttempt(routeFor(home+"watch/sm10"), 0, false, func() {})
	state.apply(other)
	other.allComments = n.allComments
	other.applyCommentNG(nil)
	n = other
	v.Frame()
	if first, _ := n.commentList.Visible(); first != 0 {
		t.Fatalf("anchor leaked to unrelated video: %d", first)
	}
}
