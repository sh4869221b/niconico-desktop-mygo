package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/sh4869221b/niconico-desktop-mygo/internal/nicourl"
)

func readSessionCookie(list func(mygo.CookieFilter) ([]mygo.Cookie, error), target string, now time.Time) (*http.Cookie, error) {
	u, err := url.Parse(target)
	if err != nil || !sessionEndpoint(u) {
		return nil, errSignIn
	}
	values, err := list(mygo.CookieFilter{URL: target, Name: "user_session"})
	if err != nil {
		return nil, errors.New("ログイン情報を読み取れませんでした")
	}
	for _, value := range values {
		if value.Name != "user_session" || !value.Secure ||
			value.Domain != ".nicovideo.jp" && value.Domain != apiHost && value.Domain != "."+apiHost ||
			!value.Expires.IsZero() && !value.Expires.After(now) {
			continue
		}
		c := &http.Cookie{Name: value.Name, Value: value.Value, Secure: true, HttpOnly: true}
		if c.Value != "" && c.Valid() == nil {
			return c, nil
		}
	}
	return nil, errSignIn
}

func (b *browser) navigate(link string) {
	if nicourl.ParseNavigation(link) == nil {
		return
	}
	b.libraryExpanded = false
	if link == login {
		b.loginHelp = true
		b.updateBrowseSurface()
		return
	}
	b.loginHelp = false
	b.updateBrowseSurface()
	r := routeFor(link)
	if r.kind == screenVideo {
		b.rememberVideoDetails(r)
	}
	if r.kind == screenOfficial {
		b.openOfficial(link)
		return
	}
	b.openNative(b.searchDefault.apply(r), true)
	b.nativeVisit().searchPin = ""
}

func (b *browser) openNative(r screenRoute, add bool) {
	var reused catalogPage
	refiltered := false
	if add && r.collectionQuery != "" {
		reused, refiltered = b.refilterCurrentCollection(r, time.Now())
	}
	b.libraryExpanded = false
	b.loginHelp = false
	b.updateBrowseSurface()
	b.showSearchRoute(r)
	checkLogin := b.official && b.closeOfficial()
	if add && (b.index == -1 || b.navigation[b.index] != r) {
		b.cancelSearchTagLookup(errSearchTagDeparture)
		if b.index >= 0 {
			b.nativeVisit()
		}
		b.navigation = append(b.navigation[:b.index+1], r)
		clear(b.nativeVisits[b.index+1:])
		b.nativeVisits = append(b.nativeVisits[:b.index+1], nil)
		b.index++
		if len(b.navigation) > 100 {
			b.navigation = b.navigation[1:]
			b.nativeVisits[0] = nil
			b.nativeVisits = b.nativeVisits[1:]
			b.index--
		}
		b.trimCatalogHistory(false)
	}
	if refiltered {
		b.cancelLoad()
		b.presentNativeResult(reused, nil)
		b.lookupMissingSnapshotMetadata(reused)
		if b.win != nil {
			// TODO(mygo 1.0): w.Invalidate() only repaints in 1.0, and runs no view again: keep what the view shows in signals, and set them (from a goroutine, in c.Post or w.Update)
			b.win.Invalidate()
		}
	} else {
		b.refreshNative()
	}
	if checkLogin {
		b.checkLogin()
	}
}

func (b *browser) moveNative(delta int) {
	next := b.index + delta
	if next >= 0 && next < len(b.navigation) {
		b.cancelSearchTagLookup(errSearchTagDeparture)
		b.libraryExpanded = false
		b.index = next
		b.trimCatalogHistory(false)
		b.showSearchRoute(b.navigation[next])
		visit := b.nativeVisit()
		visit.restoreFocus = visit.focusLink != ""
		if visit.hasPage && (visit.page.publicDetailAt.IsZero() || time.Since(visit.page.publicDetailAt) < publicDetailHistoryTTL) {
			b.cancelLoad()
			b.result, b.resultErr, b.busy, b.status = visit.page, nil, false, visit.page.searchMode
			defer b.catalogChanged()
			if route := b.navigation[next]; route.kind == screenVideo {
				b.result.details = b.result.details.withFallback(b.knownVideoDetails[route.link])
			}
			if b.win != nil {
				// TODO(mygo 1.0): w.Invalidate() only repaints in 1.0, and runs no view again: keep what the view shows in signals, and set them (from a goroutine, in c.Post or w.Update)
				b.win.Invalidate()
			}
			b.resumeSearchTagLookup(visit)
			return
		}
		b.refreshNative()
	}
}

func (b *browser) pageNative(delta int) {
	if b.index < 0 {
		return
	}
	r := b.navigation[b.index]
	if page := r.page + delta; page >= 0 && page <= maxCatalogPage {
		pin := b.nativeVisit().searchPin
		b.openNative(r.withPage(page), true)
		b.nativeVisit().searchPin = pin
	}
}

func (b *browser) cancelLoad() {
	b.cancelSearchTagLookup(context.Canceled)
	if b.cancel != nil {
		b.cancel()
		b.cancel = nil
	}
	if b.thumbnails != nil {
		b.thumbnails.setVisible(nil)
	}
	b.epoch++
}

func (b *browser) refreshNative() {
	b.cancelLoad()
	if b.index < 0 || b.closed || b.official {
		return
	}
	r, epoch := b.navigation[b.index], b.epoch
	tagGeneration := b.searchTagCache.generation
	fallback := b.knownVideoDetails[r.link]
	if r.kind == screenVideo {
		// An explicit load supersedes every older visit to this video,
		// including when the refresh is canceled or reports removal.
		for i, visit := range b.nativeVisits {
			if visit != nil && !visit.page.publicDetailAt.IsZero() && b.navigation[i].key == r.key {
				visit.dropPage()
			}
		}
	}
	ticket := uint64(0)
	if r.ownList() {
		ticket = b.loginEvidence.issue()
	}
	b.result, b.resultErr, b.busy, b.status = catalogPage{}, nil, r.kind != screenHome, ""
	b.catalogChanged()
	if !b.busy {
		if b.win != nil {
			// TODO(mygo 1.0): w.Invalidate() only repaints in 1.0, and runs no view again: keep what the view shows in signals, and set them (from a goroutine, in c.Post or w.Update)
			b.win.Invalidate()
		}
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	b.cancel = cancel
	go func() {
		defer cancel()
		p, err := b.catalog.load(ctx, r)
		b.onCatalogMain(func() {
			if b.closed || b.official || b.epoch != epoch {
				return
			}
			if ticket != 0 {
				result, retry := b.ownListLoginResult(ticket, err)
				if retry {
					b.refreshNative()
					return
				}
				if ticket < b.loginEvidence.barrier || errors.Is(result, errSignIn) {
					p = catalogPage{}
				}
				err = result
			}
			b.applyCatalogContext(r, &p)
			b.retireCollectionScans(r, err)
			lookupTags := err == nil && p.supportsSnapshotLookup()
			if lookupTags && p.searchMode == signedInSearchMode {
				lookupTags = tagGeneration == b.searchTagCache.generation
				if lookupTags {
					p = b.searchTagCache.apply(p, time.Now())
				}
			}
			b.presentNativeResult(p, err)
			if r.kind == screenVideo {
				b.result.details = b.result.details.withFallback(fallback)
			}
			if err == nil {
				b.updatePinTitle(r.target, b.currentTitle())
			}
			if b.win != nil {
				b.win.Invalidate()
			}
			if lookupTags {
				b.lookupMissingSnapshotMetadata(p)
			}
		})
	}()
	if b.win != nil {
		b.win.Invalidate()
	}
}

func (b *browser) lookupMissingSnapshotMetadata(page catalogPage) {
	if page.supportsSnapshotLookup() &&
		slices.ContainsFunc(page.items, func(item card) bool { return page.missingSnapshotID(item) != "" }) {
		b.startSearchTagLookup(b.nativeVisit(), false)
	}
}

func (b *browser) onCatalogMain(fn func()) {
	if b.dispatchCatalog != nil {
		b.dispatchCatalog(fn)
		return
	}
	mygo.RunOnMain(fn)
}

func (b *browser) applySearchTagUpdate(epoch uint64, page catalogPage) bool {
	if b.closed || b.official || b.epoch != epoch {
		return false
	}
	b.result = page
	visit := b.nativeVisit()
	visit.page = page
	visit.revealUpdatedTitle = true
	b.catalogChanged()
	return true
}

// The main WebView handles browsing and login. The playback window owns watch pages.
func (b *browser) playOfficialLink(view *mygo.WebView, raw string, alreadyNavigated bool) bool {
	r := routeFor(raw)
	if r.kind != screenVideo {
		return false
	}
	go mygo.RunOnMain(func() {
		if b.closed || !b.official || b.web != view {
			return
		}
		if alreadyNavigated {
			if view.Page().URL() != raw {
				return
			}
			// A within-document or history navigation can bypass OnWillNavigate.
			// Destroy the view before starting playback so the main window cannot keep playing.
			target := b.source
			if nicourl.ParseNavigation(target) == nil {
				target = b.officialTarget
			}
			b.web = nil
			b.updateBrowseSurface()
			view.Destroy()
			b.openOfficial(target)
		}
		// A watch redirect can be intercepted before it can finish loading.
		// Complete the account visit before handing the URL to the player.
		b.finishOfficialLogin(&b.officialLogin, raw)
		b.openPlayer(r.target)
	})
	return true
}

func (b *browser) openOfficial(target string) {
	b.libraryExpanded = false
	b.loginHelp = false
	b.updateBrowseSurface()
	if nicourl.ParseNavigation(target) == nil || b.closed {
		return
	}
	if routeFor(target).kind == screenVideo {
		b.openPlayer(target)
		return
	}
	b.cancelLoad()
	b.trackOfficialLogin(&b.officialLogin, target)
	b.showSearchRoute(routeFor(target))
	b.official, b.officialTarget = true, target
	b.updateBrowseSurface()
	b.beginOfficialLoading()
	// TODO(mygo 1.0): w.Invalidate() only repaints in 1.0, and runs no view again: keep what the view shows in signals, and set them (from a goroutine, in c.Post or w.Update)
	b.win.Invalidate()
	go mygo.RunOnMain(func() {
		if b.closed || !b.official || b.officialTarget != target {
			return
		}
		if b.web == nil {
			b.attachOfficial()
		} else {
			b.loadOfficial(target)
		}
	})
}

func (b *browser) closeOfficial() bool {
	checkLogin := b.leaveOfficialLogin(&b.officialLogin)
	view := b.web
	b.loginHelp = false
	b.updateBrowseSurface()
	b.officialLoading = false
	b.web, b.official, b.loaded = nil, false, false
	b.updateBrowseSurface()
	b.source, b.status = "", ""
	if view != nil {
		// Destroy the previous view rather than leaving hidden playback running.
		go mygo.RunOnMain(view.Destroy)
	}
	return checkLogin
}

func (b *browser) leaveOfficial() {
	b.libraryExpanded = false
	checkLogin := b.closeOfficial()
	if b.index >= 0 {
		b.showSearchRoute(b.navigation[b.index])
	}
	b.refreshNative()
	if checkLogin {
		b.checkLogin()
	}
}

func (b *browser) drawNative() {
	if b.catalogRevision == nil {
		b.catalogRevision = ui.NewSignal(uint64(0))
	}
	ui.DynamicOn(b.catalogRevision.Get, func(uint64) { b.drawCatalogPage() })
}

func (b *browser) catalogChanged() {
	if b.catalogRevision != nil {
		b.catalogRevision.Set(b.catalogRevision.Peek() + 1)
	}
}

func (b *browser) drawCatalogPage() {
	c := ui.Current()
	if b.index < 0 {
		return
	}
	r, p := b.navigation[b.index], b.result
	message := b.resultStatus(r)
	if message != b.announcedResult || b.epoch != b.announcedResultEpoch {
		b.announcedResult, b.announcedResultEpoch = message, b.epoch
		if message != "" {
			c.Announce(message)
		}
	}
	epoch := b.epoch
	// Keep the controls in the same focus scope while changing sort or page.
	// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For
	scope := c.Key(r.kind).Key(r.key)
	// TODO(mygo 1.0): Bind is gone: keep the element with .Ref(&el)
	ui.Column(scope).Ref(&b.contentRegion).Style(s.Grow(1), s.MinWidth(0), s.Padding(14, 16), s.Gap(10)).Busy(b.busy).Label("結果領域").Children(func() {
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if r.kind == screenHome {
			ui.Text(scope, "ニコニコ動画").Style(s.FontSize(29), s.FontWeight(s.Bold)).Focusable().Ref(&b.contentFocus)
			ui.Text(scope, "ログインせずに動画を検索できます。上の入力欄にキーワードやタグを入力してください。")
			// TODO(mygo 1.0): this handler changes b.searchInput.field, b.focusSearch, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			ui.PrimaryButton(scope, "例：初音ミクを検索欄に入れる").OnClick(func() {
				b.searchInput.field = "初音ミク"
				b.syncSearchControls()
				b.searchFocus.Focus()
			})
			ui.Text(scope, "結果の画像は再生、タイトルは詳細を開きます。気に入ったページは「☆ 登録」で保存できます。")
			ui.Row(scope).Style(s.Gap(8), s.Wrap(true)).Children(func() {
				ui.Button(scope, "自分のマイリスト").OnClick(func() {
					b.navigate(mylists)
				})
				ui.Button(scope, "ニコニコ公式トップ").OnClick(func() {
					b.openOfficial(home)
				})
			})
			return
		}
		header := ui.ScrollView(scope.Key("catalog-header")).Style(s.Width(s.Fill), s.MinHeight(0))
		if !b.busy && b.resultErr == nil {
			// Keep the list or detail pane reachable even when headings and notices wrap.
			// TODO(mygo 1.0): .MaxHeightPercent is an attribute now: put s.MaxHeightPercent(…) in the element's Style, given a signal or a function of the state
			header.MaxHeightPercent(75)
		}
		header.Children(func() {
			ui.Column(scope).Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
				b.drawCatalogHeader(scope, r, p, epoch)
			})
		})
		if b.epoch != epoch || b.busy || b.resultErr != nil {
			return
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if len(p.items) != 0 {
			introRows := 0
			if p.author != "" || p.summary != "" || len(p.links) > 0 {
				introRows = 1
			}
			visit := b.nativeVisit()
			keys := visit.keysFor(p.items, introRows)
			rows := make([]catalogListRow, len(keys))
			for i, key := range keys {
				rows[i] = catalogListRow{key: key, index: i}
			}
			revealUpdatedTitle := visit.revealUpdatedTitle
			visit.revealUpdatedTitle = false
			list := ui.List(rows, func(row catalogListRow) catalogRowKey { return row.key }, func(row catalogListRow, _ ui.ListRow) {
				if row.index < introRows {
					ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() { b.drawCatalogIntro(p) })
					return
				}
				b.drawCatalogItem(r.kind, p.items[row.index-introRows], visit, revealUpdatedTitle)
			}).Style(s.Grow(1), s.MinHeight(0), s.Gap(6))
			visit.list = list
			if visit.listScroll == nil {
				visit.listScroll = ui.NewScrollState()
			}
			list.TrackScroll(visit.listScroll)
			if visit.restoreFocus {
				index := slices.IndexFunc(p.items, func(item card) bool { return item.link == visit.focusLink })
				if index < 0 {
					visit.restoreFocus = false
				} else if visit.revealFocus {
					list.Reveal(index+introRows, 0, 36)
				}
				visit.revealFocus = false
			}
			ui.OnCleanup(func() {
				if visit.list == list {
					visit.list = nil
				}
			})
			if thumbnails := b.thumbnails; thumbnails != nil {
				ui.Watch(func() [2]float32 {
					return [2]float32{visit.listScroll.Y(), visit.listScroll.MaxY()}
				}, func(_, _ [2]float32) {
					start, end := list.Visible()
					start, end = max(0, start-introRows), min(len(p.items), end-introRows)
					if start < end {
						thumbnails.setVisible(p.items[start:end])
					} else {
						thumbnails.setVisible(nil)
					}
				})
			}
			return
		}
		ui.ScrollView(scope).Style(s.Grow(1), s.MinHeight(0)).Children(func() {
			ui.Column(scope).Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
				b.drawCatalogIntro(scope, p)
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if p.emptyNotice != "" {
					ui.Text(scope, p.emptyNotice).Style(s.TextColor(s.Palette.TextMuted))
				} else if r.kind == screenSearch {
					ui.Text(scope, "該当する動画はありません。").Style(s.TextColor(s.Palette.TextMuted))
				} else if r.kind != screenVideo {
					ui.Text(scope, "表示する項目はありません。").Style(s.TextColor(s.Palette.TextMuted))
				}
			})
		})
	})
}

func (b *browser) drawCatalogHeader(r screenRoute, p catalogPage, epoch uint64) {
	scope := ui.Current()
	title := p.title
	if title == "" {
		title = r.key
	}
	if title == "" {
		title = "マイリスト"
	}
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if r.kind == screenSearch {
		_, label := canonical(r.link)
		ui.Text(label).Style(s.TextColor(s.Palette.TextMuted))
	}
	// TODO(mygo 1.0): Bind is gone: keep the element with .Ref(&el)
	heading := ui.Text(title).Style(s.FontSize(24), s.FontWeight(s.Bold)).Focusable().Ref(&b.contentFocus)
	// TODO(mygo 1.0): c.Size() returns a ui.Reader[ui.Size] (.Get().Width, .Get().Height) in 1.0: read it with Get in a binding to follow it
	if width, _ := scope.Size(); r.kind == screenSearch && width < 900 {
		// The full query is also available in the editable search field.
		// TODO(mygo 1.0): .Ellipsis is an attribute now: put s.Ellipsis(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .MaxLines is an attribute now: put s.MaxLines(…) in the element's Style, given a signal or a function of the state
		heading.MaxLines(2).Ellipsis("…").Tooltip(title)
	}
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if r.kind == screenVideo {
		ui.Text(videoDetailText(r, p)).Style(s.TextColor(s.Palette.TextMuted))
	}
	actions := ui.Row().Style(s.Gap(8), s.Wrap(true), s.Align(s.Center))
	notice := listSearchNotice(r.kind)
	var filter *collectionFilterControls
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if notice != "" {
		// TODO(mygo 1.0): ui.Local is gone: make the state in the component with ui.NewSignal, and clean up with ui.OnCleanup
		filter = ui.Local(actions, "collection filter", func() collectionFilterControls { return collectionFilterControls{} })
	}
	actions.Children(func() {
		// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		switch r.kind {
		case screenSearch:
			b.drawSearchSort(r)
		case screenVideo:
			ui.PrimaryButton("再生").OnClick(func() {
				b.openPlayer(r.target)
			})
		case screenUser:
			ui.Button("公開マイリスト").OnClick(func() {
				b.navigate(home + "user/" + r.key + "/mylist")
			})
			ui.Button("シリーズ").OnClick(func() {
				b.navigate(home + "user/" + r.key + "/series")
			})
		case screenUserSeries:
			ui.Button("投稿動画").OnClick(func() {
				b.navigate(home + "user/" + r.key + "/video")
			})
		case screenSeries:
			// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
			if target := p.publisher.seriesURL(); target != "" && ui.Button("投稿者のシリーズ").Clicked() {
				b.navigate(target)
			}
		case screenUserLists:
			ui.Button("投稿動画").OnClick(func() {
				b.navigate(home + "user/" + r.key + "/video")
			})
		case screenOwnLists, screenOwnList:
			// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
			if r.kind == screenOwnList && ui.Button("自分のマイリスト").Clicked() {
				b.navigate(mylists)
			}
		}
		officialLabel := "公式ページ"
		if r.kind == screenUser || r.kind == screenList || r.kind == screenOwnList {
			officialLabel = "公式ページで絞り込み・並べ替え"
		}
		// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if r.kind != screenVideo && ui.Button(officialLabel).Clicked() {
			b.openOfficial(r.target)
		}
		if filter != nil && r.collectionQuery == "" && !filter.open {
			button := ui.Button("一覧全体を絞り込む")
			if filter.focusButton {
				filter.focusButton = false
				// TODO(mygo 1.0): .Focus() gives the focus once and returns nothing in 1.0 (called every frame, it kept it): in a view, .AutoFocus(); from a handler, el.Focus()
				button.Focus()
			}
			// TODO(mygo 1.0): this handler changes filter.open, filter.focusInput, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			button.OnClick(func() {
				filter.open, filter.focusInput = true, true
			})
		}
	})
	if filter != nil {
		ui.Text(notice).Style(s.TextColor(s.Palette.TextMuted))
		if filter.open || r.collectionQuery != "" {
			b.drawCollectionFilter(r, p, filter)
		}
	}
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if r.collectionQuery == "" && (r.page > 0 || p.more || r.kind == screenSearch) {
		ui.Row().Style(s.Gap(8), s.Wrap(true), s.Align(s.Center)).Children(func() {
			ui.Button("最初のページ").Disabled(r.page == 0).OnClick(func() {
				b.openNative(r.withPage(0), true)
			})
			ui.Button("前へ").Disabled(b.busy || r.page == 0).OnClick(func() {
				b.pageNative(-1)
			})
			ui.Textf("%d ページ", r.page+1)
			if r.kind == screenSearch {
				pageControls := ui.Row().Key(r.page).Style(s.Gap(4))
				value := ui.Local(pageControls, "page number", func() string { return strconv.Itoa(r.page + 1) })
				pageControls.Children(func() {
					input := ui.TextInput(value).Label("移動先ページ").Style(s.Width(72))
					page, valid := p.searchPageNumber(*value)
					// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
					// TODO(mygo 1.0): Submitted() is gone: run the code in .OnSubmit(func() { … })
					if ui.Button("指定ページへ").Disabled(b.busy || !valid).Clicked() || input.Submitted() && !b.busy && valid {
						b.openNative(r.withPage(page), true)
					}
				})
			}
			ui.Button("次へ").Disabled(b.busy || !p.more || r.page == maxCatalogPage).OnClick(func() {
				b.pageNative(1)
			})
		})
	}
	if b.epoch != epoch {
		return
	}
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if r.kind == screenSearch && !b.busy && b.resultErr == nil {
		ui.Text(p.searchRange(r)).Style(s.TextColor(s.Palette.TextMuted))
		ui.Text(searchSourceNotice(p.searchMode)).Style(s.TextColor(s.Palette.TextMuted))
	}
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if b.busy {
		ui.Text("読み込み中…").Style(s.TextColor(s.Palette.TextMuted))
		return
	}
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if b.resultErr != nil {
		if r.kind == screenSearch {
			ui.Text("同じ条件で「再試行」するか、「公式ページ」を開いてください。並べ替えを変更する場合は上の選択欄から選べます。")
		}
		ui.Text(b.resultErr.Error())
		// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
		if !errors.Is(b.resultErr, errSignIn) && ui.Button("再試行").Clicked() {
			b.refreshNative()
		}
		return
	}
	if p.hasSnapshotTags {
		ui.Text("一部のタグはスナップショットの索引から取得しました。最新のタグは動画詳細で確認できます。").Style(s.TextColor(s.Palette.TextMuted))
	}
	if p.hasSnapshotPosted {
		ui.Text("一部の投稿日時はスナップショットの索引から取得しました。").Style(s.TextColor(s.Palette.TextMuted))
	}
}

func (b *browser) resultStatus(r screenRoute) string {
	if r.kind == screenHome {
		return ""
	}
	if b.busy {
		return "読み込み中…"
	}
	if b.resultErr != nil {
		return b.resultErr.Error()
	}
	if r.kind == screenVideo {
		return "動画情報を読み込みました。"
	}
	return fmt.Sprintf("このページに%d件の結果を読み込みました。", len(b.result.items))
}

func (b *browser) drawSearchSort(r screenRoute) {
	current, ascending := r.searchSort()
	choice := current.label
	order := "降順"
	if ascending {
		order = "昇順"
	}
	ui.Text("並べ替え").Style(s.TextColor(s.Palette.TextMuted))
	// TODO(mygo 1.0): ui.Select takes a signal in 1.0, not a pointer: keep choice in a *ui.Signal and pass it
	// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
	changed := ui.Select(&choice, searchSortLabels).Label("並べ替え").Style(s.Width(160)).Changed()
	if current.snapshotKey != "" {
		// TODO(mygo 1.0): ui.Select takes a signal in 1.0, not a pointer: keep order in a *ui.Signal and pass it
		// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
		changed = ui.Select(&order, []string{"降順", "昇順"}).Label("並び順").Style(s.Width(74)).Changed() || changed
	}
	if changed {
		for _, sort := range searchSorts {
			if sort.label == choice {
				pin := b.nativeVisit().searchPin
				b.rememberSearchSort(sort, order == "昇順")
				b.rememberSavedSearchSort(pin, sort, order == "昇順")
				b.openNative(r.withSearchSort(sort, order == "昇順"), true)
				b.nativeVisit().searchPin = pin
				break
			}
		}
	}
	if current.urlKey == "f" || current.urlKey == "n" {
		direction := "新しい順"
		if ascending {
			direction = "古い順"
		}
		ui.Text(direction).Style(s.TextColor(s.Palette.TextMuted))
	}
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if b.searchSortNotice != "" {
		ui.Text(b.searchSortNotice)
		ui.Button("並べ替えの保存を再試行").OnClick(func() {
			sort, _ := findSearchSort(b.searchDefault.Sort)
			b.rememberSearchSort(sort, b.searchDefault.Ascending)
		})
	}
}

func (b *browser) drawCatalogIntro(p catalogPage) {
	scope := ui.Current()
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if r := b.navigation[b.index]; r.kind == screenVideo {
		drawPreviousView(b.lastViewedAt(r.link))
		ui.Text("タグ").Style(s.FontWeight(s.Bold))
		notice := "タグ情報を取得できませんでした。"
		if p.tagsKnown {
			notice = "タグはありません。"
		}
		b.drawVideoTags(p.tags, notice)
	}
	if p.author != "" {
		ui.Text(p.author).Style(s.TextColor(s.Palette.TextMuted))
	}
	if len(p.description) != 0 && p.summary != "" {
		b.drawDescription(p.description)
	} else if p.summary != "" {
		ui.Text(p.summary)
	}
	for i, link := range p.links {
		if slices.ContainsFunc(p.description, func(part descriptionPart) bool { return part.text != "" && part.link.title == link.title }) {
			continue
		}
		// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For
		row := scope.Key(fmt.Sprintf("link-%d", i))
		ui.Button(row, link.title).OnClick(func() {
			b.followDescription(link.link)
		})
	}
}

func (b *browser) drawCatalogItem(kind screenKind, item card, visit *catalogVisit, revealUpdatedTitle bool) {
	if item.link == "" {
		ui.Column().Style(s.Width(s.Fill), s.Gap(4), s.Padding(6, 8), s.Background(s.Palette.Surface)).Children(func() {
			ui.Text(item.title)
			ui.Text(item.summary).Style(s.TextColor(s.Palette.TextMuted))
		})
		return
	}
	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(10), s.Padding(6, 8), s.Radius(6), s.Background(s.Palette.Surface)).Children(func() {
		// TODO(mygo 1.0): drawThumbnail no longer takes a context: give the key to the element it makes with .Key
		b.drawThumbnail(item)
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(4), s.Align(s.Start)).Children(func() {
			title := ui.Button("").Label(item.title).Tooltip(item.title).Style(s.Width(s.Fill), s.MinWidth(0), s.Justify(s.Start)).Children(func() {
				ui.Text(item.title).Style(s.MaxLines(2))
			})
			// Preserve a visible focus target across row remeasurement, but
			// respect manual scrolling if the user already left it offscreen.
			// TODO(mygo 1.0): .InView takes ui.InViewOptions{Amount, Margin} and returns a ui.Reader[bool] in 1.0: read it with Get in a binding
			if revealUpdatedTitle && title.Focused() && title.InView() {
				// TODO(mygo 1.0): .ScrollIntoView takes ui.ScrollIntoViewOptions{Align: …} in 1.0 (zero: as little as shows it) and returns nothing
				title.ScrollIntoView()
			}
			if visit.restoreFocus && visit.focusLink == item.link {
				visit.restoreFocus = false
				// TODO(mygo 1.0): .Focus() gives the focus once and returns nothing in 1.0 (called every frame, it kept it): in a view, .AutoFocus(); from a handler, el.Focus()
				title.Focus()
			}
			// TODO(mygo 1.0): this handler changes visit.focusLink, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			title.OnClick(func() {
				visit.focusLink = item.link
				b.navigate(item.link)
			})
			if item.summary != "" {
				ui.Text(strings.TrimSpace(item.summary)).Style(s.TextColor(s.Palette.TextMuted), s.FontSize(12), s.MaxLines(2))
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if b.thumbnails != nil && !item.masked && b.thumbnails.failed(item.thumbnail) {
				ui.Button("画像を再試行").OnClick(func() {
					b.thumbnails.retry(item.thumbnail)
				})
			}
			drawPreviousView(b.lastViewedAt(item.link))
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if kind == screenSearch {
				p := videoPublisher{item.ownerName, item.owner}
				if p.videos != "" {
					name := p.name
					if name == "" {
						name = "投稿者"
					}
					// TODO(mygo 1.0): metadataButton no longer takes a context: give the key to the element it makes with .Key
					metadataButton(name, p.linkLabel(), 240).OnClick(func() {
						b.browseInMain(p.videos)
					})
				} else if p.name != "" {
					ui.Text(p.name).Style(s.SingleLine(true), s.Ellipsis("…"), s.MaxWidth(240), s.MinWidth(0)).Focusable().Tooltip(p.name)
				}
			}
			switch kind {
			case screenSearch, screenSeries, screenUser, screenList, screenOwnList:
				if !item.masked {
					b.drawCatalogVideoMetadata(kind, item)
				}
			}
		})
		// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if item.owner != "" && kind != screenSearch && kind != screenUser && ui.Button("投稿者").Clicked() {
			b.navigate(item.owner)
		}
	})
}

func (b *browser) drawCatalogVideoMetadata(kind screenKind, item card) {
	posted := item.sortMetrics["f"]
	if posted != "" {
		posted = "投稿日時：" + posted
		ui.Text(posted).Style(s.TextColor(s.Palette.TextMuted), s.FontSize(12))
	}
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if kind == screenSearch {
		if metric := item.searchMetric(b.navigation[b.index]); metric != "" && metric != posted {
			ui.Text(metric).Style(s.TextColor(s.Palette.TextMuted), s.FontSize(12))
		}
	}
	if item.tagsKnown {
		b.drawVideoTags(item.tags, "タグはありません。")
	} else {
		ui.Text("タグ未取得（タイトルで詳細を開く）").Style(s.TextColor(s.Palette.TextMuted))
	}
}

type thumbnailPress struct {
	x, y     float32
	canceled bool
}

func (press *thumbnailPress) input(ev ui.InputEvent) bool {
	// TODO(mygo 1.0): this ui.InputKind is gone: use OnPointer (ui.PointerEvent), OnPointerMove, OnKey (ui.KeyEvent), OnScroll, OnPinch and OnTouch
	switch ev.Kind {
	case ui.InputPointerDown:
		if ev.Button == 0 {
			*press = thumbnailPress{x: ev.X, y: ev.Y, canceled: ev.Clicks > 1}
		}
	case ui.InputPointerMove, ui.InputPointerUp:
		if ev.Button == 0 {
			dx, dy := ev.X-press.x, ev.Y-press.y
			press.canceled = press.canceled || ev.Canceled || dx*dx+dy*dy > 36
		}
	case ui.InputScroll:
		press.canceled = true
	case ui.InputKeyDown:
		press.canceled = false
	}
	return false
}

func (b *browser) drawThumbnail(item card) {
	scope := ui.Current()
	width := float32(112)
	// TODO(mygo 1.0): c.Size() returns a ui.Reader[ui.Size] (.Get().Width, .Get().Height) in 1.0: read it with Get in a binding to follow it
	if w, _ := scope.Size(); w < 900 {
		width = 84
	}
	height := width * 9 / 16

	r := routeFor(item.link)
	label := item.title + " を開く"
	if r.kind == screenVideo {
		label = item.title + " を再生"
	}
	button := ui.ButtonBase().Size(width, height).Label(label).Tooltip(label).Style(s.Radius(4), s.Background(s.Palette.
		Background), s.BorderWidth(1), s.BorderColor(s.Palette.
		Border), s.Cursor(s.CursorPointer))
	// TODO(mygo 1.0): ui.Local is gone: make the state in the component with ui.NewSignal, and clean up with ui.OnCleanup
	press := ui.Local(button, "thumbnail press", func() thumbnailPress { return thumbnailPress{} })
	// TODO(mygo 1.0): HandleInput is gone: use OnPointer, OnPointerMove, OnKey, OnScroll and OnTouch
	button.HandleInput(press.input).Children(func() {
		var img *ui.Bitmap
		if b.thumbnails != nil {
			img = b.thumbnails.image(item.thumbnail)
		}
		if img != nil {
			ui.Image(img).Fit(ui.Contain).Style(s.Width(s.Fill), s.Height(s.Fill), s.Radius(4)).IgnoreInput(true).AccessHidden(true)
		} else {
			symbol, note := thumbnailFallback(item, b.thumbnails)
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center)).IgnoreInput(true).AccessHidden(true).Children(func() {
				ui.Text(symbol).Style(s.FontSize(18))
				ui.Text(note).Style(s.FontSize(10), s.TextColor(s.Palette.TextMuted))
			})
		}
	})
	// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
	if button.Clicked() && !press.canceled {
		if r.kind == screenVideo {
			b.openPlayer(r.target)
		} else {
			b.navigate(item.link)
		}
	}
}

func listSearchNotice(kind screenKind) string {
	switch kind {
	case screenUser:
		return "投稿日時の新しい順で表示しています。別の並び順は公式ページで選べます。"
	case screenList:
		return "作成者が設定した既定の順序で表示しています。別の並び順は公式ページで選べます。"
	case screenOwnList:
		return "一覧の既定の順序で表示しています。別の並び順は公式ページで選べます。"
	}
	return ""
}

func searchSourceNotice(mode string) string {
	if mode == "スナップショット検索" {
		return "スナップショット検索に切り替えました。選択した並び順を保持しています。検索インデックスの更新には時差があり、最新の結果と異なる場合があります。更新時刻は取得できません。"
	}
	return mode + "の結果です。結果の更新時刻は取得できません。最新の状況は公式ページでも確認できます。"
}

// Keep the known author when moving between their collections.
func (b *browser) applyCatalogContext(r screenRoute, p *catalogPage) {
	if r.kind != screenUser && r.kind != screenUserLists {
		return
	}
	if p.publisher.name != "" {
		if b.userNames == nil {
			b.userNames = make(map[string]string)
		}
		b.userNames[r.key] = p.publisher.name
	}
	name := b.userNames[r.key]
	if name == "" {
		name = "ユーザー" + r.key
	}
	if r.kind == screenUserLists {
		p.title = name + " の公開マイリスト"
	} else {
		p.title = name + " の投稿動画"
	}
}
