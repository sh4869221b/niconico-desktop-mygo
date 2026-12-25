package main

import (
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/sh4869221b/niconico-mygo-shared/mygo"
)

// Only the catalog uses this WebView2 cookie adapter. Playback, thumbnail
// requests and third-party content have separate destination policies.
func newSessionCatalog(session *mygo.Session) catalog {
	return newCatalog(func(target string) (*http.Cookie, error) {
		return readSessionCookie(session.Cookies.List, target, time.Now())
	})
}

func sessionEndpoint(u *url.URL) bool {
	if u.Scheme != "https" || u.Host != apiHost || u.User != nil {
		return false
	}
	if u.Path == accountSearchPath || u.Path == accountStatusPath {
		return true
	}
	if id, ok := strings.CutPrefix(u.Path, "/v2/series/"); ok && numeric(id, 12) {
		return true
	}
	if user, ok := strings.CutPrefix(u.Path, "/v1/users/"); ok {
		if id, ok := strings.CutSuffix(user, "/series"); ok && numeric(id, 9) {
			return true
		}
	}
	const base = "/v1/users/me/mylists"
	id, ok := strings.CutPrefix(u.Path, base+"/")
	return u.Path == base || ok && numeric(id, 12)
}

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

// Validate the destination before consulting WebView2 and recheck
// cancellation after the potentially blocking profile lookup.
func (c catalog) attachSession(req *http.Request) error {
	if !sessionEndpoint(req.URL) || c.session == nil {
		return errSignIn
	}
	cookie, err := c.session(req.URL.String())
	if canceled := req.Context().Err(); canceled != nil {
		return canceled
	}
	if err != nil && !errors.Is(err, errSignIn) {
		return errSessionUnavailable
	}
	if err != nil || cookie == nil || cookie.Name != "user_session" || !cookie.Secure ||
		cookie.Value == "" || cookie.Valid() != nil {
		return errSignIn
	}
	req.AddCookie(cookie)
	return nil
}
