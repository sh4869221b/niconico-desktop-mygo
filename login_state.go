package main

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/egoist/mygo"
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

func (b *browser) checkLogin() {
	b.checkLoginWith(nil, 0)
}

func (b *browser) checkLoginWith(probe func(context.Context, catalog, uint64, *mygo.DiagnosticAuthSTATiming) (loginState, bool), source int) {
	if b.closed || b.session == nil {
		return
	}
	// Explicit checks also service any pending periodic refresh.
	b.loginDeferred = false
	b.loginDrainInvalid = true
	if b.loginCancel != nil {
		b.loginCancel()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	b.loginCancel = cancel
	b.loginCheck++
	check := b.loginCheck
	retryList := !b.official && b.index >= 0 && (b.navigation[b.index].kind == screenOwnLists || b.navigation[b.index].kind == screenOwnList) && b.resultErr != nil
	epoch := b.epoch
	b.loginBusy = true
	b.win.Invalidate()
	finishTiming := authCheckTiming(source)
	go func() {
		defer cancel()
		var state loginState
		valid := true
		var timing *mygo.DiagnosticAuthSTATiming
		if probe == nil {
			state = b.catalog.checkLogin(ctx)
		} else {
			timing = newAuthSTATiming()
			state, valid = probe(ctx, b.catalog, check, timing)
		}
		finishTiming()
		disposition := 0
		finishQueue := timing.Begin(mygo.DiagnosticAuthUIQueue)
		mygo.RunOnMain(func() {
			finishQueue()
			finishApply := timing.Begin(mygo.DiagnosticAuthUIApply)
			defer finishApply()
			if b.closed || b.loginCheck != check {
				return
			}
			b.loginCancel = nil
			b.loginBusy = false
			if valid {
				b.loginState = state
				disposition = 1
			} else {
				b.loginSTAUnavailable = true
				b.retireDiagnosticAuthSTA()
				disposition = 2
			}
			b.scheduleDeferredLogin()
			if valid && retryList && !b.official && b.epoch == epoch {
				b.refreshNative()
			}
			b.win.Invalidate()
			if probe == nil {
				b.prewarmDiagnosticAuthSTA()
			}
		})
		if probe != nil {
			authSTADisposition(check, disposition, timing)
		}
	}()
}

// The shared profile can change without a full document navigation.
func (b *browser) watchLogin() {
	ctx, cancel := context.WithCancel(context.Background())
	b.stopLoginWatch = cancel
	go func() {
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				mygo.RunOnMain(func() {
					if !b.tryDiagnosticAuthTick() {
						b.periodicLoginTick(func() { b.checkLoginWith(nil, 1) }, b.scheduleDeferredLogin)
					}
				})
			}
		}
	}()
}
