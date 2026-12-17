package main

import (
	"context"
	"encoding/json"
	"errors"
	"time"
)

const accountStatusPath = "/v1/users/me"

type loginState uint8

const (
	loginUnknown loginState = iota
	loginChecking
	loginGuest
	loginAuthenticated
)

func (s loginState) label() string {
	switch s {
	case loginChecking:
		return "ログイン状態を確認中…"
	case loginGuest:
		return "未ログイン"
	case loginAuthenticated:
		return "ログイン済み"
	default:
		return "ログイン状態を確認できません"
	}
}

func (c catalog) checkLogin(ctx context.Context) loginState {
	data, err := c.request(ctx, apiHost, accountStatusPath, nil, true)
	if errors.Is(err, errSignIn) {
		return loginGuest
	}
	if err != nil {
		return loginUnknown
	}
	var result struct {
		Meta struct{ Status int }
		Data map[string]json.RawMessage
	}
	if json.Unmarshal(data, &result) != nil {
		return loginUnknown
	}
	switch result.Meta.Status {
	case 401:
		return loginGuest
	case 200:
		if len(result.Data) > 0 {
			return loginAuthenticated
		}
	}
	return loginUnknown
}

// loginEvidence orders completed checks and protected operations, and makes
// everything issued before a visit to the account site obsolete.
type loginEvidence struct {
	next, applied, barrier uint64
}

func (e *loginEvidence) issue() uint64 {
	e.next++
	return e.next
}

func (e *loginEvidence) accepts(ticket uint64) bool {
	return ticket > e.applied && ticket >= e.barrier
}

func (b *browser) loginToolbarChanged() {
	if signal := b.loginToolbarRevision; signal != nil {
		signal.Set(signal.Peek() + 1)
	}
}

func (b *browser) setLoginFromEvidence(ticket uint64, state loginState) bool {
	if !b.loginEvidence.accepts(ticket) {
		return false
	}
	defer b.loginToolbarChanged()
	b.loginCheckUncertain = state == loginUnknown
	if b.loginCheckUncertain {
		return false
	}
	b.loginEvidence.applied = ticket
	if state == loginAuthenticated {
		b.loginRequired = false
	} else {
		b.searchTagCache.clear()
		b.dropOwnListPages()
		if b.clearVisibleOwnList(errSignIn) {
			b.loginRequired = true
		}
	}
	b.loginState = state
	return true
}

func (b *browser) requireLogin(ticket uint64) bool {
	if !b.setLoginFromEvidence(ticket, loginGuest) {
		return false
	}
	b.loginRequired = true
	b.loginToolbarChanged()
	if b.win != nil {
		b.win.Invalidate()
	}
	return true
}

func (r screenRoute) ownList() bool { return r.kind == screenOwnLists || r.kind == screenOwnList }

func (b *browser) ownListOpen() bool {
	return !b.official && b.index >= 0 && b.index < len(b.navigation) && b.navigation[b.index].ownList()
}

func (b *browser) dropOwnListPages() {
	for i, visit := range b.nativeVisits {
		if visit != nil && b.navigation[i].ownList() {
			visit.dropPage()
		}
	}
}

func (b *browser) clearVisibleOwnList(err error) bool {
	if !b.ownListOpen() || b.busy || b.resultErr != nil {
		return false
	}
	b.presentNativeResult(catalogPage{}, err)
	return true
}

// Only the caller with the current navigation epoch may present a result.
// A response that straddled a newer sign-in may retry with a fresh ticket.
func (b *browser) ownListLoginResult(ticket uint64, err error) (result error, retry bool) {
	if ticket < b.loginEvidence.barrier {
		if b.loginEvidence.applied >= b.loginEvidence.barrier && b.loginState == loginAuthenticated {
			return nil, true
		}
		return errSessionUnavailable, false
	}
	if errors.Is(err, errSignIn) {
		if b.requireLogin(ticket) || b.loginRequired {
			return err, false
		}
		if ticket < b.loginEvidence.applied && b.loginState == loginAuthenticated {
			return nil, true
		}
		return errSessionUnavailable, false
	}
	if err == nil {
		if ticket < b.loginEvidence.applied {
			// A newer check may have observed a different profile session.
			// Discard these rows even when both requests succeeded.
			if b.loginState == loginGuest {
				b.loginRequired = true
				b.loginToolbarChanged()
				return errSignIn, false
			}
			return nil, true
		}
		b.setLoginFromEvidence(ticket, loginAuthenticated)
	}
	return err, false
}

func (b *browser) checkLogin() { b.checkLoginAfter(nil) }

func (b *browser) checkLoginAfter(complete func(loginState, bool)) {
	if b.closed || b.session == nil {
		return
	}
	if b.loginCancel != nil {
		b.loginCancel()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	b.loginCancel = cancel
	ticket := b.loginEvidence.issue()
	b.loginCheck = ticket
	epoch := b.epoch
	catalog := b.catalog
	b.loginBusy = true
	b.loginToolbarChanged()
	if b.win != nil {
		b.win.Invalidate()
	}
	go func() {
		defer cancel()
		state := catalog.checkLogin(ctx)
		b.onCatalogMain(func() {
			if b.closed || b.loginCheck != ticket {
				if complete != nil {
					complete(loginUnknown, false)
				}
				return
			}
			b.loginCancel = nil
			b.loginBusy = false
			defer b.loginToolbarChanged()
			applied := b.setLoginFromEvidence(ticket, state)
			// A completed account switch must discard the prior profile's
			// cached rows before deciding whether to reload the current list.
			if complete != nil {
				if !applied {
					state = loginUnknown
				}
				complete(state, true)
			}
			if applied && state == loginAuthenticated && b.epoch == epoch && b.ownListOpen() && b.resultErr != nil {
				b.refreshNative()
			}
			if b.win != nil {
				b.win.Invalidate()
			}
		})
	}()
}
