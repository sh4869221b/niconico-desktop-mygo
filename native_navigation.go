package main

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"time"

	"github.com/sh4869221b/niconico-desktop-mygo/internal/nicourl"
	"github.com/sh4869221b/niconico-mygo-shared/mygo"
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
			b.applyNativeLoad(r, epoch, tagGeneration, ticket, fallback, p, err)
		})
	}()
	if b.win != nil {
		b.win.Invalidate()
	}
}

// catalogResultCurrent is shared by load completion and incremental tag updates.
func (b *browser) catalogResultCurrent(epoch uint64) bool {
	return !b.closed && !b.official && b.epoch == epoch
}

// applyNativeLoad runs only on the catalog owner thread, independently of
// rendering. An invalidated request never changes page, error or selection.
func (b *browser) applyNativeLoad(r screenRoute, epoch, tagGeneration, ticket uint64, fallback videoDetails, p catalogPage, err error) {
	if !b.catalogResultCurrent(epoch) {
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
	if !b.catalogResultCurrent(epoch) {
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
