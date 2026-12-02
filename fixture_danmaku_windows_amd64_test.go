//go:build mygo_experiment_mpv && mygo_compare_danmaku

package main

import "testing"

func TestTaggedFixtureDanmakuOptInPolicy(t *testing.T) {
	if configure, err := prepareFixtureDanmaku(nil); configure != nil || err != nil {
		t.Fatal("tagged build applied a policy without the explicit option")
	}
	if configure, err := prepareFixtureDanmaku([]string{fixtureDanmakuFlag, "relative.json"}); configure != nil || err == nil {
		t.Fatal("accepted a relative receipt path")
	}
	var r fixtureDanmakuReceipt
	b := &browser{}
	n := &nativePlayer{}
	r.apply(b)
	b.applyNativeDisplay(n, true)
	b.observeFixtureDanmaku(true, n.showComments, b.nativeDisplay.Danmaku)
	if !r.FixtureOverrideApplied || r.First == nil || !r.First.MyGoReduceMotion ||
		!r.First.DanmakuShown || r.First.DanmakuPolicy != "show" || r.DisplayStateChanged {
		t.Fatalf("incorrect initial motion receipt: %+v", r)
	}
	b.observeFixtureDanmaku(true, false, "hide")
	b.observeFixtureDanmaku(true, true, "show")
	if !r.DisplayStateChanged || *r.First != *r.Last {
		t.Fatal("temporary changes must remain recorded even after restoring the original setting")
	}
}
