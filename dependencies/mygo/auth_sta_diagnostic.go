//go:build windows && amd64 && !mygo_nowebview && mygo_auth_sta_diagnostic

package mygo

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/egoist/mygo/internal/platform"
)

// DiagnosticAuthCookieReader is an opt-in experiment for the account-check
// worker. The result belongs to the normal in-process HTTP request path.
func (m CookiesModule) DiagnosticAuthCookieReader() (func(context.Context, CookieFilter) ([]Cookie, error), error) {
	result := nativeCall(func(done func(nativeResult)) {
		store, ok := m.store(done)
		if !ok {
			return
		}
		app, ok := backend().App().(interface {
			DiagnosticCookieReader(platform.DataStore) (func(context.Context, string, string) ([]platform.Cookie, error), error)
		})
		if !ok {
			done(nativeResult{err: errors.New("authentication STA unavailable")})
			return
		}
		read, err := app.DiagnosticCookieReader(store)
		done(nativeResult{list: read, err: err})
	})
	if result.err != nil {
		return nil, result.err
	}
	read := result.list.(func(context.Context, string, string) ([]platform.Cookie, error))
	return func(ctx context.Context, f CookieFilter) ([]Cookie, error) {
		rows, err := read(ctx, f.URL, f.Name)
		if err != nil {
			return nil, err
		}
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
		return values, nil
	}, nil
}
