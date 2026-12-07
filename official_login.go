package main

import (
	"strings"

	"github.com/sh4869221b/niconico-desktop-mygo/internal/nicourl"
)

const accountSettings = "https://account.nicovideo.jp/my/account"

// Only the account visit is tracked. Ordinary video-site navigation does
// not trigger a session lookup.
type officialLoginVisit struct {
	pending bool
	action  officialLoginAction
}

type officialLoginAction uint8

const (
	noOfficialLoginAction officialLoginAction = iota
	officialSignIn
	officialSignOut
)

func officialLoginPage(raw string) (account bool, action officialLoginAction, settings bool) {
	u := nicourl.ParseNavigation(raw)
	if u == nil {
		return false, noOfficialLoginAction, false
	}
	account = strings.EqualFold(u.Hostname(), "account.nicovideo.jp")
	if !account && !nicourl.IsVideoHost(u.Hostname()) {
		return false, noOfficialLoginAction, false
	}
	path := strings.TrimRight(u.Path, "/")
	part, _, _ := strings.Cut(strings.TrimPrefix(path, "/"), "/")
	switch part {
	case "login":
		action = officialSignIn
	case "logout":
		action = officialSignOut
	}
	return account, action, account && path == "/my/account"
}

func (v *officialLoginVisit) enter(raw string) bool {
	account, action, _ := officialLoginPage(raw)
	if !account && action == noOfficialLoginAction {
		return false
	}
	started := !v.pending || action != noOfficialLoginAction && action != v.action
	v.pending = true
	if action != noOfficialLoginAction {
		v.action = action
	}
	return started
}

func (v *officialLoginVisit) finish(raw string) bool {
	if !v.pending || nicourl.ParseNavigation(raw) == nil {
		return false
	}
	account, action, settings := officialLoginPage(raw)
	if action != noOfficialLoginAction || account && !(settings && v.action != noOfficialLoginAction) {
		return false
	}
	return v.leave()
}

func (v *officialLoginVisit) leave() bool {
	pending := v.pending
	*v = officialLoginVisit{}
	return pending
}

func (b *browser) trackOfficialLogin(visit *officialLoginVisit, raw string) {
	if visit.enter(raw) {
		b.invalidateLoginEvidence()
	}
}

func (b *browser) invalidateLoginEvidence() {
	b.loginEvidence.barrier = b.loginEvidence.issue()
	b.searchTagCache.clear()
	if b.loginCancel != nil {
		b.loginCancel()
		b.loginCancel = nil
	}
	b.loginCheck = 0
	b.loginBusy = false
	b.loginToolbarChanged()
}

func (b *browser) finishOfficialLogin(visit *officialLoginVisit, raw string) {
	action := visit.action
	if visit.finish(raw) {
		b.returnFromOfficialLogin(action != noOfficialLoginAction)
		b.checkLogin()
	}
}

func (b *browser) leaveOfficialLogin(visit *officialLoginVisit) bool {
	// The shared session may already have changed before the load finishes.
	accountChanged := visit.action != noOfficialLoginAction
	if !visit.leave() {
		return false
	}
	b.returnFromOfficialLogin(accountChanged)
	return true
}

func (b *browser) returnFromOfficialLogin(accountChanged bool) {
	b.invalidateLoginEvidence()
	if accountChanged {
		b.dropOwnListPages()
		b.clearVisibleOwnList(errSessionUnavailable)
	}
}
