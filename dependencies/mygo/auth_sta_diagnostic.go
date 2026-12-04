//go:build windows && amd64 && !mygo_nowebview && mygo_auth_sta_diagnostic

package mygo

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/egoist/mygo/internal/authsta"
	"github.com/egoist/mygo/internal/platform"
)

// DiagnosticAuthCookieReader is an opt-in experiment for the account-check
// worker. The result belongs to the normal in-process HTTP request path.
func (m CookiesModule) DiagnosticAuthCookieReader(timing *DiagnosticAuthSTATiming) (func(context.Context, CookieFilter) ([]Cookie, error), error) {
	result := nativeCall(func(done func(nativeResult)) {
		store, ok := m.store(func(r nativeResult) {
			done(nativeResult{err: authsta.FromError(authsta.Store, r.err)})
		})
		if !ok {
			return
		}
		app, ok := backend().App().(interface {
			DiagnosticCookieReader(platform.DataStore, *authsta.Timing) (func(context.Context, string, string) ([]platform.Cookie, error), error)
		})
		if !ok {
			done(nativeResult{err: authsta.Reject(authsta.Bridge)})
			return
		}
		read, err := app.DiagnosticCookieReader(store, timing)
		done(nativeResult{list: read, err: err})
	})
	if result.err != nil {
		var failure *authsta.Failure
		if errors.As(result.err, &failure) {
			return nil, failure
		}
		return nil, authsta.FromError(authsta.Bridge, result.err)
	}
	read := result.list.(func(context.Context, string, string) ([]platform.Cookie, error))
	return func(ctx context.Context, f CookieFilter) ([]Cookie, error) {
		rows, err := read(ctx, f.URL, f.Name)
		if err != nil {
			return nil, err
		}
		return diagnosticAuthCookies(rows), nil
	}, nil
}

func diagnosticAuthCookies(rows []platform.Cookie) []Cookie {
	values := make([]Cookie, 0, len(rows))
	for _, c := range rows {
		values = append(values, Cookie{c.Name, c.Value, strings.ToLower(c.Domain), c.Path, c.Expires, c.Secure, c.HTTPOnly, CookieSameSite(c.SameSite)})
	}
	slices.SortStableFunc(values, func(a, b Cookie) int {
		if c := strings.Compare(a.Domain, b.Domain); c != 0 {
			return c
		}
		return strings.Compare(a.Path, b.Path)
	})
	return values
}

// DiagnosticRetainedAuthSTA owns one opt-in controller for periodic checks.
type DiagnosticRetainedAuthSTA struct {
	owner *platform.DiagnosticRetainedAuth
}

// StartDiagnosticRetainedAuthSTA snapshots the named store on the application
// thread and starts the owner asynchronously. WaitReady is for a worker.
func (m CookiesModule) StartDiagnosticRetainedAuthSTA() (*DiagnosticRetainedAuthSTA, error) {
	var owner *platform.DiagnosticRetainedAuth
	var result error
	onMain(func() {
		store, err := m.s.dataStore()
		if err != nil {
			result = authsta.FromError(authsta.Store, err)
			return
		}
		app, ok := backend().App().(interface {
			NewDiagnosticRetainedAuth(platform.DataStore) (*platform.DiagnosticRetainedAuth, error)
		})
		if !ok {
			return
		}
		owner, result = app.NewDiagnosticRetainedAuth(store)
	})
	if result != nil {
		return nil, result
	}
	if owner == nil {
		return nil, authsta.Reject(authsta.Bridge)
	}
	return &DiagnosticRetainedAuthSTA{owner: owner}, nil
}

func (a *DiagnosticRetainedAuthSTA) WaitReady() error      { return a.owner.Ready() }
func (a *DiagnosticRetainedAuthSTA) Stop()                 { a.owner.Stop() }
func (a *DiagnosticRetainedAuthSTA) Done() <-chan struct{} { return a.owner.Done }

func (a *DiagnosticRetainedAuthSTA) Read(ctx context.Context, f CookieFilter, timing *DiagnosticAuthSTATiming) ([]Cookie, error) {
	rows, err := a.owner.Read(ctx, f.URL, f.Name, timing)
	if err != nil {
		return nil, err
	}
	return diagnosticAuthCookies(rows), nil
}

// DiagnosticAuthSTAStatus exposes numeric fields only. Verification can be
// unavailable after a successful cookie transport, which is not a fallback.
func DiagnosticAuthSTAStatus(err error, accountUnavailable bool) (stage, reason int, hasHRESULT bool, hresult uint32) {
	status := authsta.Details(authsta.Account, err)
	if err == nil && accountUnavailable {
		status.Reason = authsta.AccountUnavailable
	}
	return status.Stage, status.Reason, status.HasHRESULT, status.HRESULT
}
