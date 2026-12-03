package main

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/egoist/mygo"
)

const accountStatusPath = "/v1/users/me"

type loginTimingKey struct{}

const (
	loginTick uint8 = iota + 1
	loginDispatch
	loginDispatchEnd
	loginSkipped
	loginCheckStart
	loginCookieStart
	loginCookieEnd
	loginHTTPStart
	loginHTTPEnd
	loginApplyStart
	loginApplyEnd
	loginDiscarded
	loginInitialOrManual
	loginWatchStart
	loginApplyQueued
	loginDeferredTick
	loginCatchUp
)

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

func (b *browser) checkLogin() { b.checkLoginObserved(0) }

func (b *browser) checkLoginObserved(id uint64) {
	if b.closed || b.session == nil {
		return
	}
	b.loginDeferred = 0 // Any actual check services the pending refresh.
	if b.loginCancel != nil {
		b.loginCancel()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	if id == 0 {
		id = markLogin(0, loginInitialOrManual)
	}
	if id != 0 {
		ctx = context.WithValue(ctx, loginTimingKey{}, id)
		markLogin(id, loginCheckStart)
	}
	b.loginCancel = cancel
	b.loginCheck++
	check := b.loginCheck
	retryList := !b.official && b.index >= 0 && (b.navigation[b.index].kind == screenOwnLists || b.navigation[b.index].kind == screenOwnList) && b.resultErr != nil
	epoch := b.epoch
	b.loginBusy = true
	b.win.Invalidate()
	go func() {
		defer cancel()
		state := b.catalog.checkLogin(ctx)
		if id != 0 {
			markLogin(id, loginApplyQueued)
		}
		mygo.RunOnMain(func() {
			if b.closed || b.loginCheck != check {
				if id != 0 {
					markLogin(id, loginDiscarded)
				}
				return
			}
			if id != 0 {
				markLogin(id, loginApplyStart)
				defer markLogin(id, loginApplyEnd)
			}
			b.loginCancel = nil
			b.loginBusy = false
			b.loginState = state
			b.scheduleDeferredLogin()
			if retryList && !b.official && b.epoch == epoch {
				b.refreshNative()
			}
			b.win.Invalidate()
		})
	}()
}

// The shared profile can change without a full document navigation.
func (b *browser) watchLogin() {
	ctx, cancel := context.WithCancel(context.Background())
	b.stopLoginWatch = cancel
	go func() {
		markLogin(0, loginWatchStart)
		if delay := loginWatchDelay(); delay != 0 {
			timer := time.NewTimer(delay)
			defer timer.Stop()
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
			}
		}
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				id := markLogin(0, loginTick)
				mygo.RunOnMain(func() {
					if id != 0 {
						markLogin(id, loginDispatch)
						defer markLogin(id, loginDispatchEnd)
					}
					b.periodicLoginTick(id)
				})
			}
		}
	}()
}
