// Package authdemo implements a loopback round trip with a synthetic provider.
package authdemo

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"fmt"
	"html/template"
	"net"
	"net/http"
	"net/url"
	"sync"
	"time"
)

type Result int

const (
	Success Result = iota + 1
	Denied
	Canceled
	TimedOut
	Failed
)

type Attempt struct {
	URL    string
	Done   <-chan Result
	cancel func() bool
}

func (a *Attempt) Cancel() bool { return a.cancel() }

var providerPage = template.Must(template.New("provider").Parse(`<!doctype html>
<html lang="ja"><meta charset="utf-8"><meta name="viewport" content="width=device-width">
<title>MyGo ブラウザー連携試験</title>
<h1>MyGo ブラウザー連携試験</h1><p>ダミーの結果をアプリに返します。入力する情報はありません。</p>
<form method="post">
<button name="decision" value="approve">成功を返す</button>
<button name="decision" value="deny">拒否を返す</button>
</form></html>`))

func Start(timeout time.Duration) (*Attempt, error) {
	state, providerKey := rand.Text(), rand.Text()
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	host := l.Addr().String()
	base := "http://" + host
	providerPath := "/demo/" + providerKey
	deadline := time.Now().Add(timeout)
	results := make(chan Result, 1)
	stop := make(chan struct{})
	var mu sync.Mutex
	finished := false
	finish := func(result Result) Result {
		mu.Lock()
		defer mu.Unlock()
		if finished {
			return 0
		}
		if !time.Now().Before(deadline) {
			result = TimedOut
		}
		finished = true
		results <- result
		close(stop)
		return result
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET "+providerPath, func(w http.ResponseWriter, r *http.Request) {
		// Preserve the same-origin form POST Origin without exposing the URL across origins.
		w.Header().Set("Referrer-Policy", "same-origin")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_ = providerPage.Execute(w, nil)
	})
	mux.HandleFunc("POST "+providerPath, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Origin") != base {
			http.Error(w, "invalid origin", http.StatusForbidden)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 256)
		if r.ParseForm() != nil || len(r.PostForm["decision"]) != 1 {
			http.Error(w, "invalid decision", http.StatusBadRequest)
			return
		}
		query := url.Values{"state": {state}}
		switch r.PostForm.Get("decision") {
		case "approve":
			query.Set("code", "demo-ok")
		case "deny":
			query.Set("error", "access_denied")
		default:
			http.Error(w, "invalid decision", http.StatusBadRequest)
			return
		}
		http.Redirect(w, r, "/callback?"+query.Encode(), http.StatusSeeOther)
	})
	mux.HandleFunc("GET /callback", func(w http.ResponseWriter, r *http.Request) {
		query, err := url.ParseQuery(r.URL.RawQuery)
		if err != nil || len(query["state"]) != 1 ||
			subtle.ConstantTimeCompare([]byte(query.Get("state")), []byte(state)) != 1 {
			http.Error(w, "invalid state", http.StatusBadRequest)
			return
		}
		var result Result
		switch {
		case len(query) == 2 && len(query["code"]) == 1 && query.Get("code") == "demo-ok":
			result = Success
		case len(query) == 2 && len(query["error"]) == 1 && query.Get("error") == "access_denied":
			result = Denied
		default:
			http.Error(w, "invalid result", http.StatusBadRequest)
			return
		}
		switch finish(result) {
		case TimedOut:
			http.Error(w, "attempt expired", http.StatusGone)
			return
		case 0:
			http.Error(w, "attempt ended", http.StatusGone)
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		fmt.Fprintln(w, "ダミー結果を受け付けました。MyGo の試験ウィンドウに戻ってください。")
	})
	server := &http.Server{
		ReadHeaderTimeout: 2 * time.Second, ReadTimeout: 3 * time.Second, WriteTimeout: 3 * time.Second,
		MaxHeaderBytes: 4096,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Referrer-Policy", "no-referrer")
			w.Header().Set("Content-Security-Policy", "default-src 'none'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'")
			if r.Host != host {
				http.Error(w, "invalid host", http.StatusMisdirectedRequest)
				return
			}
			mux.ServeHTTP(w, r)
		}),
	}
	go func() {
		if err := server.Serve(l); err != http.ErrServerClosed {
			finish(Failed)
		}
	}()
	go func() {
		timer := time.NewTimer(time.Until(deadline))
		defer timer.Stop()
		select {
		case <-timer.C:
			finish(TimedOut)
		case <-stop:
		}
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
		if server.Shutdown(ctx) != nil {
			_ = server.Close()
		}
	}()
	return &Attempt{URL: base + providerPath, Done: results, cancel: func() bool { return finish(Canceled) == Canceled }}, nil
}
