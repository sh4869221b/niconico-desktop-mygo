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

	"github.com/sh4869221b/niconico-desktop-mygo/internal/nicourl"
	"github.com/sh4869221b/niconico-mygo-shared/mygo"
	"github.com/sh4869221b/niconico-mygo-shared/mygo/ui"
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
	if b.routeOfficialSignIn(link) {
		return
	}
	b.libraryExpanded = false
	b.loginHelp = false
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
			if route := b.navigation[next]; route.kind == screenVideo {
				b.result.details = b.result.details.withFallback(b.knownVideoDetails[route.link])
			}
			if b.win != nil {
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
	if !b.busy {
		if b.win != nil {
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
	if b.routeOfficialSignIn(target) {
		return
	}
	b.libraryExpanded = false
	b.loginHelp = false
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
	b.beginOfficialLoading()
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
	b.officialLoading = false
	b.web, b.official, b.loaded = nil, false, false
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

func (b *browser) drawNative(c *ui.Context) {
	t := c.Theme()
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
	scope := c.Key(r.kind).Key(r.key)
	ui.Column(scope).Bind(&b.contentRegion).Grow(1).MinWidth(0).Padding(14, 16).Gap(10).Busy(b.busy).Label("結果領域").Children(func() {
		if r.kind == screenHome {
			ui.Text(scope, "ニコニコ動画").FontSize(29).Bold().Focusable().Bind(&b.contentFocus)
			ui.Text(scope, "ログインせずに動画を検索できます。上の入力欄にキーワードやタグを入力してください。").Wrap()
			if ui.PrimaryButton(scope, "例：初音ミクを検索欄に入れる").Clicked() {
				b.searchInput.field, b.focusSearch = "初音ミク", true
			}
			ui.Text(scope, "結果の画像は再生、タイトルは詳細を開きます。気に入ったページは「☆ 登録」で保存できます。").Wrap()
			ui.Row(scope).Gap(8).Wrap().Children(func() {
				if ui.Button(scope, "自分のマイリスト").Clicked() {
					b.navigate(mylists)
				}
				if ui.Button(scope, "ニコニコ公式トップ").Clicked() {
					b.openOfficial(home)
				}
			})
			return
		}
		header := ui.Scroll(scope.Key("catalog-header")).FillWidth().MinHeight(0)
		if !b.busy && b.resultErr == nil {
			// Keep the list or detail pane reachable even when headings and notices wrap.
			header.MaxHeightPercent(75)
		}
		header.Children(func() {
			ui.Column(scope).FillWidth().Gap(10).Children(func() {
				b.drawCatalogHeader(scope, r, p, epoch)
			})
		})
		if b.epoch != epoch || b.busy || b.resultErr != nil {
			return
		}
		if len(p.items) != 0 {
			introRows := 0
			if p.author != "" || p.summary != "" || len(p.links) > 0 {
				introRows = 1
			}
			visit := b.nativeVisit()
			listScope := scope.Key(visit)
			pane := ui.Column(listScope).Grow(1).MinHeight(0).MinWidth(0)
			state := &visit.list
			revealUpdatedTitle := visit.revealUpdatedTitle
			visit.revealUpdatedTitle = false
			// Links identify a row even if a refresh puts other rows above it.
			// A duplicate link uses its occurrence, rather than sharing focus keys.
			keys := visit.keysFor(p.items, introRows)
			state.Key = func(i int) any { return keys[i] }
			if visit.restoreFocus {
				index := slices.IndexFunc(p.items, func(item card) bool { return item.link == visit.focusLink })
				if index < 0 {
					visit.restoreFocus = false
				} else if visit.revealFocus {
					state.ScrollIntoView(index + introRows)
				}
				visit.revealFocus = false
			}
			if b.thumbnails != nil {
				first, last := state.Visible()
				start := max(0, first-introRows)
				end := min(len(p.items), last+1-introRows)
				if start < end {
					b.thumbnails.setVisible(p.items[start:end])
				} else {
					b.thumbnails.setVisible(nil)
				}
			}
			pane.Children(func() {
				ui.List(listScope, state, len(p.items)+introRows, func(i int) {
					if i < introRows {
						ui.Column(listScope).FillWidth().Gap(8).Children(func() { b.drawCatalogIntro(listScope, p) })
						return
					}
					b.drawCatalogItem(listScope, r.kind, p.items[i-introRows], visit, revealUpdatedTitle)
				}).Grow(1).MinHeight(0).Gap(6)
			})
			return
		}
		ui.Scroll(scope).Grow(1).MinHeight(0).Children(func() {
			ui.Column(scope).FillWidth().Gap(8).Children(func() {
				b.drawCatalogIntro(scope, p)
				if p.emptyNotice != "" {
					ui.Text(scope, p.emptyNotice).TextColor(t.TextMuted).Wrap()
				} else if r.kind == screenSearch {
					ui.Text(scope, "該当する動画はありません。").TextColor(t.TextMuted)
				} else if r.kind != screenVideo {
					ui.Text(scope, "表示する項目はありません。").TextColor(t.TextMuted)
				}
			})
		})
	})
}

func (b *browser) drawCatalogHeader(scope *ui.Context, r screenRoute, p catalogPage, epoch uint64) {
	t := scope.Theme()
	title := p.title
	if title == "" {
		title = r.key
	}
	if title == "" {
		title = "マイリスト"
	}
	if r.kind == screenSearch {
		_, label := canonical(r.link)
		ui.Text(scope, label).TextColor(t.TextMuted)
	}
	heading := ui.Text(scope, title).FontSize(24).Bold().Wrap().Focusable().Bind(&b.contentFocus)
	if width, _ := scope.Size(); r.kind == screenSearch && width < 900 {
		// The full query is also available in the editable search field.
		heading.MaxLines(2).Ellipsis("…").Tooltip(title)
	}
	if r.kind == screenVideo {
		ui.Text(scope, videoDetailText(r, p)).Wrap().TextColor(t.TextMuted)
	}
	actions := ui.Row(scope).Gap(8).Wrap().AlignItems(ui.Center)
	notice := listSearchNotice(r.kind)
	var filter *collectionFilterControls
	if notice != "" {
		filter = ui.Local(actions, "collection filter", func() collectionFilterControls { return collectionFilterControls{} })
	}
	actions.Children(func() {
		switch r.kind {
		case screenSearch:
			b.drawSearchSort(scope, r)
		case screenVideo:
			if ui.PrimaryButton(scope, "再生").Clicked() {
				b.openPlayer(r.target)
			}
		case screenUser:
			if ui.Button(scope, "公開マイリスト").Clicked() {
				b.navigate(home + "user/" + r.key + "/mylist")
			}
			if ui.Button(scope, "シリーズ").Clicked() {
				b.navigate(home + "user/" + r.key + "/series")
			}
		case screenUserSeries:
			if ui.Button(scope, "投稿動画").Clicked() {
				b.navigate(home + "user/" + r.key + "/video")
			}
		case screenSeries:
			if target := p.publisher.seriesURL(); target != "" && ui.Button(scope, "投稿者のシリーズ").Clicked() {
				b.navigate(target)
			}
		case screenUserLists:
			if ui.Button(scope, "投稿動画").Clicked() {
				b.navigate(home + "user/" + r.key + "/video")
			}
		case screenOwnLists, screenOwnList:
			if r.kind == screenOwnList && ui.Button(scope, "自分のマイリスト").Clicked() {
				b.navigate(mylists)
			}
		}
		officialLabel := "公式ページ"
		if r.kind == screenUser || r.kind == screenList || r.kind == screenOwnList {
			officialLabel = "公式ページで絞り込み・並べ替え"
		}
		if r.kind != screenVideo && ui.Button(scope, officialLabel).Clicked() {
			b.openOfficial(r.target)
		}
		if filter != nil && r.collectionQuery == "" && !filter.open {
			button := ui.Button(scope, "一覧全体を絞り込む")
			if filter.focusButton {
				filter.focusButton = false
				button.Focus()
			}
			if button.Clicked() {
				filter.open, filter.focusInput = true, true
			}
		}
	})
	if filter != nil {
		ui.Text(scope, notice).TextColor(t.TextMuted).Wrap()
		if filter.open || r.collectionQuery != "" {
			b.drawCollectionFilter(scope, r, p, filter)
		}
	}
	if r.collectionQuery == "" && (r.page > 0 || p.more || r.kind == screenSearch) {
		ui.Row(scope).Gap(8).Wrap().AlignItems(ui.Center).Children(func() {
			if ui.Button(scope, "最初のページ").Disabled(r.page == 0).Clicked() {
				b.openNative(r.withPage(0), true)
			}
			if ui.Button(scope, "前へ").Disabled(b.busy || r.page == 0).Clicked() {
				b.pageNative(-1)
			}
			ui.Text(scope, fmt.Sprintf("%d ページ", r.page+1))
			if r.kind == screenSearch {
				pageControls := ui.Row(scope.Key(r.page)).Gap(4)
				value := ui.Local(pageControls, "page number", func() string { return strconv.Itoa(r.page + 1) })
				pageControls.Children(func() {
					input := ui.TextInput(scope, value).Label("移動先ページ").Width(72)
					page, valid := p.searchPageNumber(*value)
					if ui.Button(scope, "指定ページへ").Disabled(b.busy || !valid).Clicked() || input.Submitted() && !b.busy && valid {
						b.openNative(r.withPage(page), true)
					}
				})
			}
			if ui.Button(scope, "次へ").Disabled(b.busy || !p.more || r.page == maxCatalogPage).Clicked() {
				b.pageNative(1)
			}
		})
	}
	if b.epoch != epoch {
		return
	}
	if r.kind == screenSearch && !b.busy && b.resultErr == nil {
		ui.Text(scope, p.searchRange(r)).TextColor(t.TextMuted).Wrap()
		ui.Text(scope, searchSourceNotice(p.searchMode)).TextColor(t.TextMuted).Wrap()
	}
	if b.busy {
		ui.Text(scope, "読み込み中…").TextColor(t.TextMuted)
		return
	}
	if b.resultErr != nil {
		if r.kind == screenSearch {
			ui.Text(scope, "同じ条件で「再試行」するか、「公式ページ」を開いてください。並べ替えを変更する場合は上の選択欄から選べます。").Wrap()
		}
		ui.Text(scope, b.resultErr.Error()).Wrap()
		if !errors.Is(b.resultErr, errSignIn) && ui.Button(scope, "再試行").Clicked() {
			b.refreshNative()
		}
		return
	}
	if p.hasSnapshotTags {
		ui.Text(scope, "一部のタグはスナップショットの索引から取得しました。最新のタグは動画詳細で確認できます。").TextColor(t.TextMuted).Wrap()
	}
	if p.hasSnapshotPosted {
		ui.Text(scope, "一部の投稿日時はスナップショットの索引から取得しました。").TextColor(t.TextMuted).Wrap()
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

func (b *browser) drawSearchSort(scope *ui.Context, r screenRoute) {
	current, ascending := r.searchSort()
	choice := current.label
	order := "降順"
	if ascending {
		order = "昇順"
	}
	ui.Text(scope, "並べ替え").TextColor(scope.Theme().TextMuted)
	changed := ui.Select(scope, &choice, searchSortLabels).Label("並べ替え").Width(160).Changed()
	if current.snapshotKey != "" {
		changed = ui.Select(scope, &order, []string{"降順", "昇順"}).Label("並び順").Width(74).Changed() || changed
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
		ui.Text(scope, direction).TextColor(scope.Theme().TextMuted)
	}
	if b.searchSortNotice != "" {
		ui.Text(scope, b.searchSortNotice).Wrap()
		if ui.Button(scope, "並べ替えの保存を再試行").Clicked() {
			sort, _ := findSearchSort(b.searchDefault.Sort)
			b.rememberSearchSort(sort, b.searchDefault.Ascending)
		}
	}
}

func (b *browser) drawCatalogIntro(scope *ui.Context, p catalogPage) {
	if r := b.navigation[b.index]; r.kind == screenVideo {
		drawPreviousView(scope, b.lastViewedAt(r.link))
		ui.Text(scope, "タグ").Bold()
		notice := "タグ情報を取得できませんでした。"
		if p.tagsKnown {
			notice = "タグはありません。"
		}
		b.drawVideoTags(scope, p.tags, notice)
	}
	if p.author != "" {
		ui.Text(scope, p.author).TextColor(scope.Theme().TextMuted).Wrap()
	}
	if len(p.description) != 0 && p.summary != "" {
		b.drawDescription(scope, p.description)
	} else if p.summary != "" {
		ui.Text(scope, p.summary).Wrap()
	}
	for i, link := range p.links {
		if slices.ContainsFunc(p.description, func(part descriptionPart) bool { return part.text != "" && part.link.title == link.title }) {
			continue
		}
		row := scope.Key(fmt.Sprintf("link-%d", i))
		if ui.Button(row, link.title).Clicked() {
			b.followDescription(link.link)
		}
	}
}

func (b *browser) drawCatalogItem(scope *ui.Context, kind screenKind, item card, visit *catalogVisit, revealUpdatedTitle bool) {
	t := scope.Theme()
	if item.link == "" {
		ui.Column(scope).FillWidth().Gap(4).Padding(6, 8).Background(t.Surface).Children(func() {
			ui.Text(scope, item.title).Wrap()
			ui.Text(scope, item.summary).TextColor(t.TextMuted).Wrap()
		})
		return
	}
	ui.Row(scope).FillWidth().AlignItems(ui.Center).Gap(10).Padding(6, 8).Radius(6).Background(t.Surface).Children(func() {
		b.drawThumbnail(scope.Key(item.link), item)
		ui.Column(scope).Grow(1).MinWidth(0).Gap(4).AlignItems(ui.Start).Children(func() {
			title := ui.Button(scope, "").Label(item.title).Tooltip(item.title).FillWidth().MinWidth(0).Justify(ui.Start).Children(func() {
				ui.Text(scope, item.title).Wrap().MaxLines(2)
			})
			// Preserve a visible focus target across row remeasurement, but
			// respect manual scrolling if the user already left it offscreen.
			if revealUpdatedTitle && title.Focused() && title.InView() {
				title.ScrollIntoView()
			}
			if visit.restoreFocus && visit.focusLink == item.link {
				visit.restoreFocus = false
				title.Focus()
			}
			if title.Clicked() {
				visit.focusLink = item.link
				b.navigate(item.link)
			}
			if item.summary != "" {
				ui.Text(scope, strings.TrimSpace(item.summary)).TextColor(t.TextMuted).FontSize(12).Wrap().MaxLines(2)
			}
			if b.thumbnails != nil && !item.masked && b.thumbnails.failed(item.thumbnail) {
				if ui.Button(scope, "画像を再試行").Clicked() {
					b.thumbnails.retry(item.thumbnail)
				}
			}
			drawPreviousView(scope, b.lastViewedAt(item.link))
			if kind == screenSearch {
				p := videoPublisher{item.ownerName, item.owner}
				if p.videos != "" {
					name := p.name
					if name == "" {
						name = "投稿者"
					}
					if metadataButton(scope.Key("publisher"), name, p.linkLabel(), 240).Clicked() {
						b.browseInMain(p.videos)
					}
				} else if p.name != "" {
					ui.Text(scope, p.name).SingleLine().Ellipsis("…").MaxWidth(240).MinWidth(0).Focusable().Tooltip(p.name)
				}
			}
			switch kind {
			case screenSearch, screenSeries, screenUser, screenList, screenOwnList:
				if !item.masked {
					b.drawCatalogVideoMetadata(scope, kind, item)
				}
			}
		})
		if item.owner != "" && kind != screenSearch && kind != screenUser && ui.Button(scope, "投稿者").Clicked() {
			b.navigate(item.owner)
		}
	})
}

func (b *browser) drawCatalogVideoMetadata(scope *ui.Context, kind screenKind, item card) {
	t := scope.Theme()
	posted := item.sortMetrics["f"]
	if posted != "" {
		posted = "投稿日時：" + posted
		ui.Text(scope, posted).TextColor(t.TextMuted).FontSize(12).Wrap()
	}
	if kind == screenSearch {
		if metric := item.searchMetric(b.navigation[b.index]); metric != "" && metric != posted {
			ui.Text(scope, metric).TextColor(t.TextMuted).FontSize(12).Wrap()
		}
	}
	if item.tagsKnown {
		b.drawVideoTags(scope, item.tags, "タグはありません。")
	} else {
		ui.Text(scope, "タグ未取得（タイトルで詳細を開く）").TextColor(t.TextMuted).Wrap()
	}
}

type thumbnailPress struct {
	x, y     float32
	canceled bool
}

func (press *thumbnailPress) input(ev ui.InputEvent) bool {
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

func (b *browser) drawThumbnail(scope *ui.Context, item card) {
	width := float32(112)
	if w, _ := scope.Size(); w < 900 {
		width = 84
	}
	height := width * 9 / 16
	t := scope.Theme()
	r := routeFor(item.link)
	label := item.title + " を開く"
	if r.kind == screenVideo {
		label = item.title + " を再生"
	}
	button := ui.ButtonBase(scope).Size(width, height).Label(label).Tooltip(label).Radius(4).
		Background(t.Background).Border(1, t.Border).Cursor(ui.CursorPointer)
	press := ui.Local(button, "thumbnail press", func() thumbnailPress { return thumbnailPress{} })
	button.HandleInput(press.input).Children(func() {
		var img *ui.Bitmap
		if b.thumbnails != nil {
			img = b.thumbnails.image(item.thumbnail)
		}
		if img != nil {
			ui.Image(scope, img).Fill().Fit(ui.Contain).Radius(4).IgnoreInput(true).AccessHidden(true)
		} else {
			symbol, note := thumbnailPlaceholder(item, b.thumbnails, r.kind)
			ui.Column(scope).Fill().AlignItems(ui.Center).Justify(ui.Center).IgnoreInput(true).AccessHidden(true).Children(func() {
				ui.Text(scope, symbol).FontSize(18)
				ui.Text(scope, note).FontSize(10).TextColor(t.TextMuted)
			})
		}
	})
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
