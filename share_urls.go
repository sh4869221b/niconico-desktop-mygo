package main

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func ordinaryShareURL(raw string) (string, string) {
	canonicalURL, kind := canonical(raw)
	switch kind {
	case "動画":
		return canonicalURL, "動画URLをコピー"
	case "キーワード検索", "タグ検索":
		return raw, "現在の検索条件をコピー"
	}
	if route := routeFor(raw); route.kind == screenList || route.kind == screenUser || route.kind == screenUserSeries || route.kind == screenSeries {
		return canonicalURL, "ページURLをコピー"
	}
	return "", "ページURLをコピー"
}
func copyURL(target string, notice func(string)) {
	c := ui.Current()
	if target == "" {
		return
	}
	c.WriteClipboardThen(target, func(err error) {
		if err != nil {
			notice("クリップボードにコピーできませんでした。")
		} else {
			notice("URLをコピーしました。")
		}
		// TODO(mygo 1.0): c.Invalidate is gone: change a signal, and what reads it updates (from a goroutine, in c.Post)
	})
}

func playerShareURLs(p *playerWindow, live playbackPage) (string, string) {
	raw := p.target
	webWatch := screenRoute{}
	if live != nil && p.document.loaded && !p.document.loading && p.failedWebTarget == "" && !p.replaceFailedWebView && !live.IsLoading() {
		shown := routeFor(live.URL())
		// The requested video can already have changed before WebView signals loading.
		if shown.kind == screenVideo && shown.link == p.webVideo {
			webWatch, raw = shown, shown.link
		}
	}
	base, _ := canonical(raw)
	if routeFor(base).kind != screenVideo {
		return "", ""
	}
	if webWatch.kind == screenVideo && !p.returningToVideo && p.restoring == nil && p.playedPosition != nil && p.playedVideo != "" &&
		p.document.video == webWatch.link && p.playedWatch.link == webWatch.link {
		return base, timedPlayerShareURL(base, p.playedPosition.seconds)
	}
	return base, ""
}

func validPlayerShareTime(seconds float64) bool {
	return seconds >= 0 && seconds < 1<<33
}

func timedPlayerShareURL(base string, seconds float64) string {
	if !validPlayerShareTime(seconds) {
		return ""
	}
	return playbackRestoreURL(base, seconds)
}

func (p *playerWindow) drawSharing(live playbackPage) {
	base, timed := playerShareURLs(p, live)
	p.drawShareButtons(func() string { return base }, func() bool { return timed != "" }, func() string { return timed })
}

func (p *playerWindow) nativeShareURL() string {
	if p.nativeShareTarget != p.target {
		p.nativeShareTarget = p.target
		p.nativeShareBase = ""
		if route := routeFor(p.target); route.kind == screenVideo {
			p.nativeShareBase = route.link
		}
	}
	return p.nativeShareBase
}

func (p *playerWindow) drawNativeSharing(n *nativePlayer) {
	p.drawShareButtons(p.nativeShareURL, n.canSharePosition, func() string {
		if p.native != n || !n.canSharePosition() {
			return ""
		}
		return timedPlayerShareURL(p.nativeShareURL(), n.stream.Position().Seconds())
	})
}

func (n *nativePlayer) canSharePosition() bool {
	return n.stream != nil && n.stream.Ready() && !n.stream.Preparing() && !n.sharePositionInvalid
}

func (p *playerWindow) drawShareButtons(base func() string, timedReady func() bool, timedURL func() string) {
	if p.shareNotice == nil {
		p.shareNotice = ui.NewSignal("")
	}
	ui.Row().Style(style.Wrap(true), style.Gap(6), style.Align(style.Center)).Children(func() {
		notice := p.shareNotice.Set
		ui.Button("動画URLをコピー").Disabled(func() bool { return base() == "" }).OnClick(func() {
			copyURL(base(), notice)
		})
		ui.Button("この時点のURLをコピー").Disabled(func() bool { return base() == "" || !timedReady() }).OnClick(func() {
			if timed := timedURL(); timed != "" {
				copyURL(timed, notice)
			} else {
				notice("現在の再生位置を取得できませんでした。")
			}
		})
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		ui.Show(func() bool { return p.shareNotice.Get() != "" }, func() {
			ui.Text(p.shareNotice).Role(ui.RoleStatus)
		})
	})
}
