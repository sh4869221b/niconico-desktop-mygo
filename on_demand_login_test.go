package main

import (
	"context"
	"errors"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sh4869221b/niconico-desktop-mygo/internal/delivery"
	"github.com/sh4869221b/niconico-mygo-shared/mygo"
	"github.com/sh4869221b/niconico-mygo-shared/mygo/ui"
)

func TestOfficialLoginVisit(t *testing.T) {
	var visit officialLoginVisit
	for _, raw := range []string{home, home + "mylist/1", home + "ranking"} {
		if visit.enter(raw) || visit.finish(raw) {
			t.Fatalf("ordinary navigation triggered a check: %s", raw)
		}
	}
	if visit.leave() {
		t.Fatal("return from ordinary browsing triggered a check")
	}

	if !visit.enter(login) || visit.enter(login+"/redirector") || visit.finish(login+"/redirector") ||
		visit.finish("https://account.nicovideo.jp/verification") {
		t.Fatal("login form or intermediate navigation triggered a check")
	}
	if !visit.finish(accountSettings) || visit.finish(accountSettings) || visit.leave() {
		t.Fatal("login completion should consume the visit once")
	}

	logout := "https://account.nicovideo.jp/logout"
	if !visit.enter(logout) || visit.finish(logout) || !visit.finish(home) || visit.leave() {
		t.Fatal("sign-out should check once after the return navigation")
	}
	if !visit.enter(accountSettings) || visit.finish(accountSettings) || !visit.leave() || visit.leave() {
		t.Fatal("leaving account settings should check once")
	}
	if !visit.enter(login) || !visit.leave() || visit.leave() {
		t.Fatal("returning from the login form should check once")
	}
	if !visit.enter(login) || !visit.finish(home+"watch/sm9") || visit.finish(home+"watch/sm9") {
		t.Fatal("watch navigation should consume the completed login visit once")
	}
}

func TestOrdinaryOfficialPagesDoNotCheckLogin(t *testing.T) {
	b := &browser{
		index: -1, official: true, session: &mygo.Session{},
		loginState: loginAuthenticated,
	}
	for _, raw := range []string{home, home + "ranking", home + "mylist/1"} {
		b.trackOfficialLogin(&b.officialLogin, raw)
		b.finishOfficialLogin(&b.officialLogin, raw)
	}
	if b.closeOfficial() || b.loginBusy || b.loginEvidence.next != 0 {
		t.Fatal("ordinary official browsing scheduled login work")
	}
}

func TestOpeningLoginDoesNotReplaceSearch(t *testing.T) {
	b := &browser{index: -1, closed: true, loginState: loginAuthenticated}
	b.navigate(home)
	view := ui.NewTester(b.draw, 1260, 850)
	if err := view.Click("ログイン"); err != nil || b.loginHelp || b.official || b.current() != home {
		t.Fatalf("login click replaced native browsing: %v", err)
	}
}

func TestOperationLoginEvidence(t *testing.T) {
	for _, tc := range []struct {
		name   string
		err    error
		expiry bool
	}{
		{"confirmed auth failure", errSignIn, true},
		{"permission", errAccessDenied, false},
		{"plain forbidden", catalogHTTPStatus(403), false},
		{"cookie store", errSessionUnavailable, false},
		{"server", catalogHTTPStatus(503), false},
		{"transport", errCatalogNetwork, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := &browser{loginState: loginAuthenticated}
			got, retry := b.ownListLoginResult(b.loginEvidence.issue(), tc.err)
			if !errors.Is(got, tc.err) || retry || b.loginRequired != tc.expiry ||
				(b.loginState == loginGuest) != tc.expiry {
				t.Fatalf("error=%v retry=%v state=%v guide=%v", got, retry, b.loginState, b.loginRequired)
			}
		})
	}
	b := &browser{loginState: loginAuthenticated}
	play, list := b.loginEvidence.issue(), b.loginEvidence.issue()
	if !b.requireLogin(list) || b.requireLogin(play) || !b.loginRequired {
		t.Fatal("simultaneous failures did not coalesce behind newer evidence")
	}
	beforeFlow := b.loginEvidence.issue()
	b.trackOfficialLogin(&b.officialLogin, login)
	duringFlow := b.loginEvidence.issue()
	if !b.officialLogin.finish(home) {
		t.Fatal("expected the return from login")
	}
	b.invalidateLoginEvidence()
	if b.requireLogin(beforeFlow) || b.requireLogin(duringFlow) {
		t.Fatal("obsolete operation reached the auth state")
	}
	fresh := b.loginEvidence.issue()
	if !b.setLoginFromEvidence(fresh, loginAuthenticated) || b.loginRequired {
		t.Fatal("confirmed sign-in did not dismiss the guide")
	}
}

func waitLoginCallback(t *testing.T, callbacks <-chan func()) {
	t.Helper()
	select {
	case fn := <-callbacks:
		fn()
	case <-time.After(5 * time.Second):
		t.Fatal("missing login or catalog completion")
	}
}

func loginTestBrowser(t *testing.T, send requestFunc) (*browser, <-chan func()) {
	t.Helper()
	callbacks := make(chan func(), 8)
	b := &browser{
		index: 0, navigation: []screenRoute{routeFor(mylists)},
		session: &mygo.Session{}, loginState: loginAuthenticated,
		dispatchCatalog: func(fn func()) { callbacks <- fn },
	}
	b.catalog = newCatalog(func(string) (*http.Cookie, error) {
		return &http.Cookie{Name: "user_session", Value: "fixture", Secure: true}, nil
	})
	b.catalog.http.Transport = send
	t.Cleanup(func() {
		if b.loginCancel != nil {
			b.loginCancel()
		}
		b.cancelLoad()
	})
	return b, callbacks
}

func TestPrivateListRetriesAfterManualRecheckSucceeds(t *testing.T) {
	var requests atomic.Int32
	b, callbacks := loginTestBrowser(t, func(r *http.Request) (*http.Response, error) {
		requests.Add(1)
		if r.URL.Path == accountStatusPath {
			return collectionResponse(map[string]any{"id": 1}), nil
		}
		return collectionResponse(map[string]any{"mylists": []map[string]any{{
			"id": 123, "name": "fixture",
		}}}), nil
	})
	b.requireLogin(b.loginEvidence.issue())
	b.presentNativeResult(catalogPage{}, errSignIn)
	b.checkLogin()
	waitLoginCallback(t, callbacks) // account check launches the reload
	waitLoginCallback(t, callbacks) // private list reload
	if b.loginRequired || b.resultErr != nil || len(b.result.items) != 1 || requests.Load() != 2 {
		t.Fatalf("manual recovery did not restore the list: guide=%v error=%v items=%d requests=%d", b.loginRequired, b.resultErr, len(b.result.items), requests.Load())
	}
}

func TestDelayedPrivate401DoesNotOverrideNewerSignIn(t *testing.T) {
	t.Run("manual recheck", func(t *testing.T) {
		testDelayedPrivate401(t, func(b *browser) { b.checkLogin() })
	})
	t.Run("return from login in player", func(t *testing.T) {
		testDelayedPrivate401(t, func(b *browser) {
			p := &playerWindow{mode: webPlayback}
			b.player = p
			b.trackOfficialLogin(&p.officialLogin, login)
			b.finishOfficialLogin(&p.officialLogin, home+"watch/sm9")
		})
	})
}

func testDelayedPrivate401(t *testing.T, recheck func(*browser)) {
	t.Helper()
	firstList := make(chan struct{})
	allowFirstResponse := make(chan struct{})
	defer func() {
		select {
		case <-allowFirstResponse:
		default:
			close(allowFirstResponse)
		}
	}()
	var lists atomic.Int32
	b, callbacks := loginTestBrowser(t, func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == accountStatusPath {
			return collectionResponse(map[string]any{"id": 1}), nil
		}
		if lists.Add(1) == 1 {
			close(firstList)
			select {
			case <-allowFirstResponse:
			case <-r.Context().Done():
				return nil, r.Context().Err()
			}
			return testResponse(http.StatusUnauthorized, ""), nil
		}
		return collectionResponse(map[string]any{"mylists": []map[string]any{{
			"id": 123, "name": "fixture",
		}}}), nil
	})

	b.refreshNative()
	select {
	case <-firstList:
	case <-time.After(5 * time.Second):
		t.Fatal("first list request did not start")
	}
	recheck(b)
	waitLoginCallback(t, callbacks)
	close(allowFirstResponse)
	waitLoginCallback(t, callbacks) // old 401 must reload without promoting a prompt
	if b.loginRequired || b.loginState != loginAuthenticated {
		t.Fatal("old 401 replaced the recent signed-in status")
	}
	waitLoginCallback(t, callbacks)
	if b.resultErr != nil || len(b.result.items) != 1 || lists.Load() != 2 {
		t.Fatalf("list recovery failed: error=%v items=%d reads=%d", b.resultErr, len(b.result.items), lists.Load())
	}
}

func TestSignedWatchLoginClassification(t *testing.T) {
	cookie := &http.Cookie{Name: "user_session", Value: "fixture", Secure: true}
	const watch = home + "api/watch/v3/sm9"
	const access = "https://" + apiHost + "/v1/watch/sm9/access-rights/hls"
	for _, tc := range []struct {
		name, target, body string
		signed, post       bool
		status             int
		expiry             bool
	}{
		{"signed HTTP 401", watch, "", true, false, 401, true},
		{"signed envelope 401", watch, `{"meta":{"status":401}}`, true, false, 200, true},
		{"signed watch 403", watch, "", true, false, 403, false},
		{"anonymous watch 401", home + "api/watch/v3_guest/sm9", "", false, false, 401, false},
		{"access 401", access, "", true, true, 401, false},
		{"access 403", access, "", true, true, 403, false},
		{"access envelope 401", access, `{"meta":{"status":401}}`, true, true, 200, false},
		{"delivery expiry", "https://" + delivery.Host + "/test", "", true, false, 410, false},
		{"watch 503", watch, "", true, false, 503, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var session *http.Cookie
			var body any
			if tc.signed {
				session = cookie
			}
			if tc.post {
				body = map[string]any{}
			}
			client := streamClient(nil)
			client.Transport = requestFunc(func(req *http.Request) (*http.Response, error) {
				_, err := req.Cookie("user_session")
				wantCookie := tc.signed && (tc.target == watch || tc.target == access)
				if (err == nil) != wantCookie {
					t.Fatal("playback credential scope changed")
				}
				return testResponse(tc.status, tc.body), nil
			})
			_, err := streamJSON[watchData](context.Background(), client, tc.target, body, "application/json", nil, session)
			if err == nil || errors.Is(err, errSignIn) != tc.expiry {
				t.Fatalf("error=%v, want session expiry=%v", err, tc.expiry)
			}
		})
	}
}

func TestPrivateHistoryIsInvalidatedAfterExpiryOrAccountAction(t *testing.T) {
	for _, tc := range []struct{ name, accountPage string }{
		{"confirmed expiry", ""},
		{"leave after logout", "https://account.nicovideo.jp/logout"},
		{"leave after sign-in", login},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := &browser{
				index: -1, closed: true, loginState: loginAuthenticated,
				closeHelpAcknowledged: true,
			}
			public := routeFor(home + "mylist/1")
			saved := routeFor(mylists)
			b.openNative(public, true)
			b.presentNativeResult(catalogPage{items: []card{{title: "public fixture", link: home + "watch/sm1"}}}, nil)
			b.openNative(saved, true)
			b.presentNativeResult(catalogPage{items: []card{{title: "private fixture", link: home + "watch/sm2"}}}, nil)
			b.openNative(routeFor(home), true)

			view := ui.NewTester(b.draw, 1260, 850)
			click := func(label string) {
				t.Helper()
				if err := view.Click(label); err != nil {
					t.Fatal(err)
				}
				view.Frame()
			}
			click("戻る")
			if b.current() != saved.target || !view.HasText("private fixture") {
				t.Fatal("valid private history was not preserved")
			}
			b.trackOfficialLogin(&b.officialLogin, accountSettings)
			b.finishOfficialLogin(&b.officialLogin, public.target)
			if !b.nativeVisit().hasPage {
				t.Fatal("a read-only account visit discarded valid private history")
			}

			if tc.accountPage != "" {
				player := &playerWindow{mode: webPlayback}
				b.player, b.closed = player, false
				b.trackOfficialLogin(&player.officialLogin, tc.accountPage)
				b.leavePlayerLogin(player)
				b.closed = true
				if b.nativeVisit().hasPage || len(b.result.items) != 0 || player.officialLogin.pending {
					t.Fatal("leaving the player after an account action retained private rows before the account response")
				}
			} else {
				err, retry := b.ownListLoginResult(b.loginEvidence.issue(), errSignIn)
				if !errors.Is(err, errSignIn) || retry {
					t.Fatal("confirmed expiry was not applied")
				}
				b.presentNativeResult(catalogPage{}, err)
			}
			click("戻る")
			if b.current() != public.target || !view.HasText("public fixture") {
				t.Fatal("account change discarded public history")
			}
			click("進む")
			if b.current() != saved.target || view.HasText("private fixture") || b.nativeVisit().hasPage {
				t.Fatal("forward from public history exposed an old private list")
			}
			click("進む")
			click("戻る")
			if b.current() != saved.target || view.HasText("private fixture") {
				t.Fatal("back from home exposed an old private list")
			}
		})
	}
}

func TestGuestStatusCheckPreservesPermissionError(t *testing.T) {
	b, callbacks := loginTestBrowser(t, func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != accountStatusPath {
			t.Errorf("unexpected automatic list read: %s", r.URL.Path)
		}
		return testResponse(http.StatusUnauthorized, ""), nil
	})
	b.presentNativeResult(catalogPage{}, errAccessDenied)
	b.checkLogin()
	waitLoginCallback(t, callbacks)
	if b.loginRequired || !errors.Is(b.resultErr, errAccessDenied) {
		t.Fatalf("an account status check replaced the permission error: %v", b.resultErr)
	}
}

func TestNewerSignInRejectsOlderSuccessfulPrivateRead(t *testing.T) {
	b := &browser{loginState: loginAuthenticated}
	old := b.loginEvidence.issue()
	b.setLoginFromEvidence(b.loginEvidence.issue(), loginAuthenticated)
	if _, retry := b.ownListLoginResult(old, nil); !retry {
		t.Fatal("private rows from before the newer check could still be displayed")
	}
}
