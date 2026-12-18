package main

import (
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sh4869221b/niconico-mygo-shared/mygo"
	"github.com/sh4869221b/niconico-mygo-shared/mygo/ui"
)

func TestOfficialLoginWindowAllowsOnlyFirstPartyHTTPS(t *testing.T) {
	for _, raw := range []string{login, accountSettings, home, "https://account.nicovideo.jp:443/login"} {
		if !officialLoginWindowURL(raw) {
			t.Errorf("rejected official destination %s", raw)
		}
	}
	for _, raw := range []string{
		"http://account.nicovideo.jp/login",
		"https://account.nicovideo.jp.example.org/login",
		"https://account.nicovideo.jp:444/login",
		"https://other.example@account.nicovideo.jp/login",
		"https://nico.ms/sm9",
		"https://ch.nicovideo.jp/",
		"javascript:alert(1)",
	} {
		if officialLoginWindowURL(raw) {
			t.Errorf("accepted disallowed destination %s", raw)
		}
	}
}

func TestOfficialLoginWindowDoesNotTreatAccountChallengesAsSuccess(t *testing.T) {
	var visit officialLoginVisit
	visit.enter(login)
	for _, raw := range []string{login, "https://account.nicovideo.jp/verify", "https://account.nicovideo.jp/2fa"} {
		if visit.finish(raw) {
			t.Fatalf("unfinished account flow was treated as a return: %s", raw)
		}
	}
	if !visit.finish(home) || visit.finish(home) {
		t.Fatal("official return was not processed exactly once")
	}
}

func TestPlayerSignInDoesNotNavigateOrReplaceThePlayer(t *testing.T) {
	p := &playerWindow{mode: webPlayback, target: home + "watch/sm9"}
	b := &browser{player: p}
	event := &mygo.NavigateEvent{URL: login, UserInitiated: true}
	b.handlePlayerWebNavigation(p, event)
	if !event.DefaultPrevented() || b.player != p || p.target != home+"watch/sm9" || p.officialLogin.pending {
		t.Fatal("player sign-in did not preserve the current player")
	}
}

func TestLoginWindowRetiresPreviousAccountLists(t *testing.T) {
	for _, interrupted := range []bool{false, true} {
		name := "verified switch"
		if interrupted {
			name = "close before verification"
		}
		t.Run(name, func(t *testing.T) {
			var accountPhase atomic.Int32
			b, callbacks := loginTestBrowser(t, func(r *http.Request) (*http.Response, error) {
				if r.URL.Path == accountStatusPath {
					if accountPhase.Load() == 0 || interrupted {
						return testResponse(http.StatusServiceUnavailable, ""), nil
					}
					return collectionResponse(map[string]any{"id": 2}), nil
				}
				return collectionResponse(map[string]any{"mylists": []map[string]any{{"id": 2, "name": "new account fixture"}}}), nil
			})
			public, private := routeFor(home+"search/fixture"), routeFor(mylists)
			b.navigation = []screenRoute{public, private, private}
			b.presentNativeResult(catalogPage{items: []card{{title: "public fixture"}}}, nil)
			for _, i := range []int{1, 2} {
				b.index = i
				b.presentNativeResult(catalogPage{items: []card{{title: "previous account fixture"}}}, nil)
			}
			b.checkLogin()
			waitLoginCallback(t, callbacks)
			view := ui.NewTester(b.draw, 1260, 850)
			if !view.HasText("previous account fixture") {
				t.Fatal("fixture must be visible before the switch")
			}
			if !b.loginCheckUncertain || !b.nativeVisits[1].hasPage {
				t.Fatal("preflight must leave the previous account cached when the account check is unavailable")
			}
			w := &loginWindow{}
			b.loginWindow = w
			b.trackOfficialLogin(&w.visit, login)
			oldTicket := b.loginEvidence.issue()
			accountPhase.Store(1)
			if interrupted {
				b.closeLoginWindow(w)
				if b.loginWindow != nil || len(b.result.items) != 0 {
					t.Fatal("closing the flow left the previous account visible during recheck")
				}
				waitLoginCallback(t, callbacks)
			} else {
				b.checkLoginWindowSession(w, func(state loginState) {
					if state != loginAuthenticated || !w.confirmed {
						t.Fatal("new account authentication was not confirmed")
					}
					b.closeLoginWindow(w)
				})
				waitLoginCallback(t, callbacks)
				view.Frame()
				if view.HasText("previous account fixture") || b.nativeVisits[1].hasPage {
					t.Fatal("successful authentication left the previous account's list available")
				}
				waitLoginCallback(t, callbacks)
				if len(b.result.items) != 1 || b.result.items[0].title != "new account fixture" {
					t.Fatalf("current list did not reload under the new account: %+v", b.result.items)
				}
			}
			view.Frame()
			if view.HasText("previous account fixture") {
				t.Fatal("the native UI still contains the previous account's rows")
			}
			if b.nativeVisits[1].hasPage || len(b.nativeVisits[1].page.items) != 0 {
				t.Fatal("previous account's private history could still be restored")
			}
			if err, retry := b.ownListLoginResult(oldTicket, nil); err == nil && !retry {
				t.Fatal("an old request could republish private rows")
			}
			b.moveNative(-2)
			view.Frame()
			if !view.HasText("public fixture") {
				t.Fatal("account change discarded public navigation history")
			}
		})
	}
}

func TestLoginWindowRestartsInFlightPrivateListAfterSwitch(t *testing.T) {
	oldStarted := make(chan struct{})
	releaseOld := make(chan struct{})
	defer close(releaseOld)
	var calls atomic.Int32
	b, callbacks := loginTestBrowser(t, func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == accountStatusPath {
			return collectionResponse(map[string]any{"id": 2}), nil
		}
		if calls.Add(1) == 1 {
			close(oldStarted)
			<-releaseOld
			return collectionResponse(map[string]any{"mylists": []map[string]any{{"id": 1, "name": "old request fixture"}}}), nil
		}
		return collectionResponse(map[string]any{"mylists": []map[string]any{{"id": 2, "name": "new request fixture"}}}), nil
	})
	w := &loginWindow{}
	b.loginWindow = w
	b.refreshNative()
	select {
	case <-oldStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("old private-list request never started")
	}
	epoch := b.epoch
	b.checkLoginWindowSession(w, func(state loginState) {
		if state != loginAuthenticated {
			t.Fatal("new session was not confirmed")
		}
		b.closeLoginWindow(w)
	})
	waitLoginCallback(t, callbacks)
	if b.epoch == epoch {
		t.Fatal("the prior request was not replaced on account change")
	}
	waitLoginCallback(t, callbacks)
	if b.resultErr != nil || len(b.result.items) != 1 || b.result.items[0].title != "new request fixture" {
		t.Fatalf("the new session's list was not displayed: %v, %+v", b.resultErr, b.result.items)
	}
}

func TestLoginWindowReloadsPrivateListRestoredDuringSessionCheck(t *testing.T) {
	b, callbacks := loginTestBrowser(t, func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == accountStatusPath {
			return collectionResponse(map[string]any{"id": 2}), nil
		}
		return collectionResponse(map[string]any{"mylists": []map[string]any{{"id": 2, "name": "new account fixture"}}}), nil
	})
	b.navigation = []screenRoute{routeFor(home + "search/fixture"), routeFor(mylists)}
	b.presentNativeResult(catalogPage{items: []card{{title: "public fixture"}}}, nil)
	b.index = 1
	b.presentNativeResult(catalogPage{items: []card{{title: "cached private fixture"}}}, nil)
	b.moveNative(-1)
	w := &loginWindow{}
	b.loginWindow = w
	b.checkLoginWindowSession(w, func(state loginState) {
		if state != loginAuthenticated {
			t.Fatal("new session was not confirmed")
		}
		b.closeLoginWindow(w)
	})
	b.moveNative(1)
	if b.busy || len(b.result.items) != 1 || b.result.items[0].title != "cached private fixture" {
		t.Fatal("private fixture was not restored from history")
	}
	waitLoginCallback(t, callbacks)
	if !b.busy {
		t.Fatal("verification did not reload the visible private list")
	}
	waitLoginCallback(t, callbacks)
	if b.resultErr != nil || len(b.result.items) != 1 || b.result.items[0].title != "new account fixture" {
		t.Fatalf("the new session's list was not displayed: %v, %+v", b.resultErr, b.result.items)
	}
}
