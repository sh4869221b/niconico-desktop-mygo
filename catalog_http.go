package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/sh4869221b/niconico-mygo-shared/bounded"
)

const apiHost = "nvapi.nicovideo.jp"
const snapshotHost = "snapshot.search.nicovideo.jp"
const snapshotSearchPath = "/api/v2/snapshot/video/contents/search"
const responseLimit = 4 << 20
const catalogRequestTimeout = 12 * time.Second

var errSessionUnavailable = errors.New("ログイン情報を確認できません。ログイン状態を再確認してください")
var errAccessDenied = errors.New("この一覧を閲覧する権限がありません。アカウントと公開設定を確認してください")
var errCatalogNetwork = errors.New("通信に失敗しました")
var errCatalogTimeout = errors.New("通信がタイムアウトしました")
var errCatalogBody = errors.New("応答を読み取れませんでした")

var errSignIn = errors.New("ニコニコへのログインが必要です")

type catalog struct {
	http *http.Client
	// Reads a matching cookie from this app's profile only, on approved account API routes.
	session func(target string) (*http.Cookie, error)
}

func newCatalog(session func(string) (*http.Cookie, error)) catalog {
	return catalog{session: session, http: &http.Client{
		Timeout: catalogRequestTimeout,
		// Do not forward credentials, even on a redirect to another Niconico host.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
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

func (c catalog) request(ctx context.Context, host, path string, q url.Values, private bool) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	switch host {
	case apiHost, snapshotHost, "ext.nicovideo.jp":
	default:
		return nil, errors.New("未対応の接続先です")
	}
	target := url.URL{Scheme: "https", Host: host, Path: path, RawQuery: q.Encode()}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return nil, errors.New("リクエストを作成できません")
	}
	req.Header.Set("User-Agent", "NiconicoDesktopMyGo/native-ui")
	if host == apiHost {
		req.Header.Set("X-Frontend-Id", "6")
		req.Header.Set("X-Frontend-Version", "0")
		req.Header.Set("Accept", "application/json")
	}
	if private {
		if err := c.attachSession(req); err != nil {
			return nil, err
		}
	}
	res, err := c.http.Do(req)
	if err != nil {
		return nil, safeCatalogRequestError(ctx, err, errCatalogNetwork, catalogHeaderTimeout)
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		if private && res.StatusCode == 401 {
			return nil, errSignIn
		}
		if private && res.StatusCode == 403 && path != accountStatusPath {
			return nil, errAccessDenied
		}
		return nil, catalogHTTPStatus(res.StatusCode)
	}
	data, err := bounded.Read(res.Body, res.ContentLength, responseLimit)
	if err != nil || len(data) > responseLimit {
		return nil, safeCatalogRequestError(ctx, err, errCatalogBody, catalogBodyTimeout)
	}
	return data, nil
}

func safeCatalogRequestError(ctx context.Context, err, fallback error, timeout catalogTimeoutStage) error {
	// Transport errors can include request URLs. Keep only the classification.
	if cause := ctx.Err(); cause != nil {
		err = cause
	}
	var networkError net.Error
	switch {
	case errors.Is(err, context.Canceled):
		return context.Canceled
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &networkError) && networkError.Timeout():
		return timeout
	default:
		return fallback
	}
}

type catalogTimeoutStage string

const (
	catalogHeaderTimeout catalogTimeoutStage = "接続または応答ヘッダー待ち"
	catalogBodyTimeout   catalogTimeoutStage = "応答本文の読み込み中"
)

func (stage catalogTimeoutStage) Error() string {
	return errCatalogTimeout.Error() + "（" + string(stage) + "）"
}

func (catalogTimeoutStage) Unwrap() error { return errCatalogTimeout }

type catalogHTTPStatus int

func (s catalogHTTPStatus) Error() string {
	return fmt.Sprintf("ニコニコから取得できませんでした（HTTP %d）", s)
}
