package main

import (
	"context"
	"errors"
	"testing"
)

func TestNativeLoadCompletionRejectsObsoleteRequests(t *testing.T) {
	r := routeFor(home + "tag/kitty?page=1")
	b := browser{navigation: []screenRoute{r}, index: 0, epoch: 10, busy: true}
	ctx, cancel := context.WithCancel(t.Context())
	b.cancel = cancel
	b.nativeVisit().focusLink = "https://www.nicovideo.jp/watch/sm9"
	b.cancelLoad()
	if ctx.Err() != context.Canceled || b.cancel != nil || b.epoch != 11 {
		t.Fatal("navigation did not invalidate the active request")
	}
	failure := errors.New("synthetic fetch failed")
	for _, e := range []uint64{10, 9} {
		b.applyNativeLoad(r, e, 0, 0, videoDetails{}, catalogPage{title: "obsolete"}, failure)
		if b.result.title != "" || b.resultErr != nil || !b.busy {
			t.Fatal("obsolete completion changed the current load")
		}
	}
	b.official = true
	b.applyNativeLoad(r, 11, 0, 0, videoDetails{}, catalogPage{}, failure)
	if b.resultErr != nil {
		t.Fatal("official-page transition accepted stale response")
	}
	b.official = false
	b.applyNativeLoad(r, 11, 0, 0, videoDetails{}, catalogPage{}, failure)
	if b.resultErr != failure || b.busy || b.nativeVisit().focusLink != "https://www.nicovideo.jp/watch/sm9" {
		t.Fatal("current error did not complete the load or changed selection")
	}
	b.closed = true
	if b.catalogResultCurrent(11) {
		t.Fatal("closed browser accepted a pending completion")
	}
}
