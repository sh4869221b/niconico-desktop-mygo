package main

import (
	"errors"
	"net/http"
	"net/url"
	"time"

	"github.com/sh4869221b/niconico-mygo-shared/mygo"
)

// Adapt the app's private WebView2 session without handing it to workers
// that load catalog pages, thumbnails, or stream fragments.
func newSessionCatalog(session *mygo.Session) catalog {
	return newCatalog(func(target string) (*http.Cookie, error) {
		return readSessionCookie(session.Cookies.List, target, time.Now())
	})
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
		if value.Domain == ".nicovideo.jp" || value.Domain == apiHost || value.Domain == "."+apiHost {
			if cookie := validSessionCookie(value, now); cookie != nil {
				return cookie, nil
			}
		}
	}
	return nil, errSignIn
}

func readPlaybackCookie(list func(mygo.CookieFilter) ([]mygo.Cookie, error), now time.Time) (*http.Cookie, error) {
	// Query the app's own WebView2 profile, not an external browser.
	values, err := list(mygo.CookieFilter{URL: home + "api/watch/v3/sm9", Name: "user_session"})
	if err != nil {
		return nil, errSignIn
	}
	// Playback reaches two hosts, so never reuse an API-only cookie.
	for _, value := range values {
		if value.Domain == ".nicovideo.jp" {
			if cookie := validSessionCookie(value, now); cookie != nil {
				return cookie, nil
			}
		}
	}
	return nil, errSignIn
}

// Callers select the allowed scope before validating the cookie itself.
func validSessionCookie(value mygo.Cookie, now time.Time) *http.Cookie {
	if value.Name != "user_session" || !value.Secure || value.Value == "" ||
		!value.Expires.IsZero() && !value.Expires.After(now) {
		return nil
	}
	cookie := &http.Cookie{Name: value.Name, Value: value.Value, Secure: true, HttpOnly: true}
	if cookie.Valid() != nil {
		return nil
	}
	return cookie
}
