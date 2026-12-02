//go:build !windows || !amd64 || !mygo_experiment_mpv || !mygo_compare_danmaku

package main

import (
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestFixtureDanmakuRequiresDiagnosticBuild(t *testing.T) {
	if configure, err := prepareFixtureDanmaku(nil); configure != nil || err != nil {
		t.Fatal("ordinary fixture options changed")
	}
	path := filepath.Join(t.TempDir(), "motion.json")
	if configure, err := prepareFixtureDanmaku([]string{"--diagnostic-danmaku-on", path}); configure != nil || err == nil {
		t.Fatal("ordinary build accepted the diagnostic override")
	}
}

func TestOrdinaryFixturePlayerFollowsOSMotion(t *testing.T) {
	for _, reduce := range []bool{false, true} {
		s, err := testNativePlaybackStream()
		if err != nil {
			t.Fatal(err)
		}
		b := &browser{nativeFixture: "http://127.0.0.1"}
		p := &playerWindow{native: &nativePlayer{stream: s, recorded: true, displayPending: true}}
		v := ui.NewTesterWith(func(c *ui.Context) { b.drawPlayer(p, c) }, 960, 560,
			ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: reduce}})
		toggle, ok := v.Access("弾幕を表示")
		s.Close()
		if !ok || toggle.Checked != !reduce || b.nativeDisplay.Danmaku != "" {
			t.Fatalf("ordinary fixture did not follow OS preference (reduce motion %t)", reduce)
		}
	}
}
