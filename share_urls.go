package main

import "github.com/sh4869221b/niconico-mygo-shared/mygo/ui"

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
func copyURL(c *ui.Context, target string, notice func(string)) {
	if target == "" {
		return
	}
	c.WriteClipboardThen(target, func(err error) {
		if err != nil {
			notice("クリップボードにコピーできませんでした。")
		} else {
			notice("URLをコピーしました。")
		}
		c.Invalidate()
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

func (p *playerWindow) drawSharing(c *ui.Context, live playbackPage) {
	base, timed := playerShareURLs(p, live)
	p.drawShareButtons(c, base, timed != "", func() string { return timed })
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

func (p *playerWindow) drawNativeSharing(c *ui.Context, n *nativePlayer) {
	base, stream := p.nativeShareURL(), n.stream
	p.drawShareButtons(c, base, n.canSharePosition(), func() string {
		return timedPlayerShareURL(base, stream.Position().Seconds())
	})
}

func (n *nativePlayer) canSharePosition() bool {
	return n.stream != nil && n.stream.Ready() && !n.stream.Preparing() && !n.sharePositionInvalid
}

func (p *playerWindow) drawShareButtons(c *ui.Context, base string, timedReady bool, timedURL func() string) {
	ui.Row(c).Wrap().Gap(6).AlignItems(ui.Center).Children(func() {
		notice := func(s string) { p.shareNotice = s }
		if ui.Button(c, "動画URLをコピー").Disabled(base == "").Clicked() {
			copyURL(c, base, notice)
		}
		if ui.Button(c, "この時点のURLをコピー").Disabled(base == "" || !timedReady).Clicked() {
			if timed := timedURL(); timed != "" {
				copyURL(c, timed, notice)
			} else {
				notice("現在の再生位置を取得できませんでした。")
			}
		}
		if p.shareNotice != "" {
			ui.Text(c, p.shareNotice).Wrap().Role(ui.RoleStatus)
		}
	})
}
