package main

import (
	"math"
	"testing"
	"time"

	"github.com/sh4869221b/niconico-mygo-shared/mygo/ui"
)

func TestVideoDetailsHaveOrdinaryShareURL(t *testing.T) {
	b := &browser{navigation: []screenRoute{routeFor(home + "watch/sm9?from=24")}, closed: true}
	v := ui.NewTester(b.draw, 1000, 700)
	if err := v.Click("動画URLをコピー"); err != nil {
		t.Fatal(err)
	}
	if v.Clipboard() != home+"watch/sm9" {
		t.Fatal("ordinary share URL missing", v.Clipboard())
	}
}

func TestSearchSharePreservesDisplayedConditions(t *testing.T) {
	raw := home + "tag/C%2B%2B?sort=v&order=a&page=4"
	b := &browser{navigation: []screenRoute{routeFor(raw)}, closed: true}
	v := ui.NewTester(b.draw, 1000, 700)
	if err := v.Click("現在の検索条件をコピー"); err != nil {
		t.Fatal(err)
	}
	if v.Clipboard() != raw {
		t.Fatal("page or search conditions lost", v.Clipboard())
	}
}
func TestPlayerSharesOnlyVerifiedPosition(t *testing.T) {
	r := routeFor(home + "watch/sm9")
	p := &playerWindow{target: r.target, webVideo: r.link, playedWatch: r, playedVideo: "sm9", playedPosition: &webPlaybackPosition{seconds: 123.9}, document: playerDocument{video: r.link, loaded: true}}
	live := reopenPage{url: r.target}
	v := ui.NewTester(func(c *ui.Context) { p.drawSharing(c, live) }, 800, 300)
	if err := v.Click("この時点のURLをコピー"); err != nil {
		t.Fatal(err)
	}
	if v.Clipboard() != home+"watch/sm9?from=123" {
		t.Fatal("incorrect timed URL", v.Clipboard())
	}
	p.document.video = home + "watch/sm10"
	_, timed := playerShareURLs(p, live)
	if timed != "" {
		t.Fatal("old video's time reused")
	}
	p.playedPosition = nil
	_, timed = playerShareURLs(p, live)
	if timed != "" {
		t.Fatal("unobserved position fabricated")
	}
}

func TestPlayerSharingRejectsOldWebViewStateDuringNavigation(t *testing.T) {
	const old, next = home + "watch/sm9", home + "watch/sm10"
	for _, tc := range []struct {
		name  string
		live  reopenPage
		setup func(*playerWindow)
		want  string
	}{
		{"reloading", reopenPage{url: old}, func(p *playerWindow) { p.document.begin() }, next},
		{"waiting for navigation callback", reopenPage{url: old}, func(*playerWindow) {}, next},
		{"live loading", reopenPage{url: old, loading: true}, func(*playerWindow) {}, next},
		{"renderer gone", reopenPage{url: old}, func(p *playerWindow) { p.document.loaded = false }, next},
		{"retained failed document", reopenPage{url: old}, func(p *playerWindow) { p.failedWebTarget = next }, next},
		{"changed before observing", reopenPage{url: next}, func(*playerWindow) {}, next},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := &playerWindow{target: next, webVideo: next, playedWatch: routeFor(old), playedVideo: "sm9", playedPosition: &webPlaybackPosition{seconds: 40}, document: playerDocument{video: old, loaded: true}}
			tc.setup(p)
			v := ui.NewTester(func(c *ui.Context) { p.drawSharing(c, tc.live) }, 800, 300)
			if err := v.Click("動画URLをコピー"); err != nil || v.Clipboard() != tc.want {
				t.Fatalf("ordinary copy = %q (%v), want %q", v.Clipboard(), err, tc.want)
			}
			_, timed := playerShareURLs(p, tc.live)
			if timed != "" {
				t.Fatalf("old sample was shareable: %q", timed)
			}
		})
	}
}

func TestOrdinaryShareDoesNotOfferAccountPages(t *testing.T) {
	for _, raw := range []string{login, mylists, mylists + "#/1"} {
		if got, _ := ordinaryShareURL(raw); got != "" {
			t.Fatalf("account page exposed as a share URL: %q", got)
		}
	}
}

func TestNativeSharingUsesTheVideoAndPositionAtClick(t *testing.T) {
	stream, err := testNativePlaybackStream()
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	stream.Pause()
	p := &playerWindow{target: "https://nico.ms/SM9?from=4", native: &nativePlayer{loadingStream: true, recorded: true}}
	b := &browser{player: p}
	v := ui.NewTester(func(c *ui.Context) { b.drawPlayer(p, c) }, 1280, 700)
	if err := v.Click("動画URLをコピー"); err != nil || v.Clipboard() != home+"watch/sm9" {
		t.Fatalf("ordinary loading URL = %q, %v", v.Clipboard(), err)
	}
	_ = v.Click("この時点のURLをコピー")
	if v.Clipboard() != home+"watch/sm9" {
		t.Fatal("unready player copied a timestamp")
	}
	p.native.stream, p.native.loadingStream = stream, false
	stream.Seek(17*time.Second + 900*time.Millisecond)
	v.Frame()
	if err := v.Click("この時点のURLをコピー"); err != nil || v.Clipboard() != home+"watch/sm9?from=17" {
		t.Fatalf("share after seek = %q, %v", v.Clipboard(), err)
	}
	p.target = home + "watch/so411?from=3"
	stream.Seek(24 * time.Second)
	if err := v.Click("この時点のURLをコピー"); err != nil || v.Clipboard() != home+"watch/so411?from=24" {
		t.Fatalf("new video share = %q, %v", v.Clipboard(), err)
	}
}

func TestShareButtonsReadTheTimestampOnlyForTimedCopy(t *testing.T) {
	var reads int
	seconds := 12.5
	p := &playerWindow{}
	base := home + "watch/sm9"
	v := ui.NewTester(func(c *ui.Context) {
		p.drawShareButtons(c, base, true, func() string {
			reads++
			return timedPlayerShareURL(base, seconds)
		})
	}, 800, 300)
	for range 20 {
		v.Frame()
	}
	if err := v.Click("動画URLをコピー"); err != nil || reads != 0 || v.Clipboard() != base {
		t.Fatalf("ordinary copy read the clock, reads=%d URL=%q error=%v", reads, v.Clipboard(), err)
	}
	if err := v.Click("この時点のURLをコピー"); err != nil || reads != 1 || v.Clipboard() != base+"?from=12" {
		t.Fatalf("timed copy = %q, reads=%d, error=%v", v.Clipboard(), reads, err)
	}
	for _, invalid := range []float64{math.NaN(), math.Inf(1), math.Inf(-1), -1, 1 << 33} {
		seconds = invalid
		if err := v.Click("この時点のURLをコピー"); err != nil || v.Clipboard() != base+"?from=12" {
			t.Fatalf("invalid time %f wrote to clipboard, error=%v", invalid, err)
		}
	}
}

func BenchmarkNativeShareTarget(b *testing.B) {
	stream, err := testNativePlaybackStream()
	if err != nil {
		b.Fatal(err)
	}
	defer stream.Close()
	p := &playerWindow{target: home + "watch/sm9?from=10", native: &nativePlayer{stream: stream}}
	_ = p.nativeShareURL()
	b.ReportAllocs()
	for b.Loop() {
		if p.nativeShareURL() == "" || !p.native.canSharePosition() {
			b.Fatal("sharing buttons are unavailable")
		}
	}
}
