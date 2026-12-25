package main

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/sh4869221b/niconico-desktop-mygo/internal/delivery"
	"github.com/sh4869221b/niconico-mygo-shared/bounded"
)

type hlsRelay struct {
	server      *http.Server
	host        string
	playlist    string
	key         [32]byte
	cookies     []*http.Cookie
	client      *http.Client
	lastFailure atomic.Pointer[string]
}

func startHLS(ctx context.Context, source nativeSource) (string, *hlsRelay, error) {
	u, err := url.Parse(source.playlist)
	if err != nil || !delivery.Allowed(u) {
		return "", nil, errors.New("invalid HLS address")
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return "", nil, err
	}
	p := &hlsRelay{host: ln.Addr().String(), playlist: u.String(), cookies: source.delivery, client: streamClient(nil)}
	if _, err := rand.Read(p.key[:]); err != nil {
		ln.Close()
		return "", nil, err
	}
	p.server = &http.Server{Handler: p, ReadHeaderTimeout: 3 * time.Second, WriteTimeout: 20 * time.Second, IdleTimeout: 20 * time.Second}
	go p.server.Serve(ln)
	context.AfterFunc(ctx, func() { p.server.Close() })
	route := p.playlistRouter()
	return route(u), p, nil
}

// A single rewrite is sequential. Reuse its keyed hash for all segments,
// keeping concurrent requests on independent hash instances.
func (p *hlsRelay) playlistRouter() func(*url.URL) string {
	m := hmac.New(sha256.New, p.key[:])
	var digest [sha256.Size]byte
	return func(u *url.URL) string {
		// The MAC authorizes only URLs seen in the upstream playlist and expires
		// when this playback closes. No credentials are passed to Media Foundation.
		raw := u.String()
		ext := delivery.Extension(u.Path, raw == p.playlist)
		m.Reset()
		data := []byte(raw)
		m.Write(data)
		token := base64.RawURLEncoding.EncodeToString(m.Sum(digest[:0]))
		return "http://" + p.host + "/" + token + "/" + base64.RawURLEncoding.EncodeToString(data) + ext
	}
}

func (p *hlsRelay) fail(w http.ResponseWriter, status int, reason string) {
	p.lastFailure.Store(&reason)
	w.WriteHeader(status)
}

// Only resolve addresses previously issued by this relay. The upstream
// request is built separately so local headers never become credentials.
func (p *hlsRelay) authorizedTarget(r *http.Request) *url.URL {
	if r.Host != p.host || (r.Method != http.MethodGet && r.Method != http.MethodHead) || r.URL.RawQuery != "" || len(r.URL.Path) > 16000 {
		return nil
	}
	token, encoded, ok := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimSuffix(encoded, path.Ext(encoded)))
	if !ok || err != nil {
		return nil
	}
	m := hmac.New(sha256.New, p.key[:])
	m.Write(raw)
	if !hmac.Equal([]byte(token), []byte(base64.RawURLEncoding.EncodeToString(m.Sum(nil)))) {
		return nil
	}
	target, err := url.Parse(string(raw))
	if err != nil || !delivery.Allowed(target) {
		return nil
	}
	return target
}

func (p *hlsRelay) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	target := p.authorizedTarget(r)
	if target == nil {
		http.NotFound(w, r)
		return
	}
	address := target.String()
	request, err := http.NewRequestWithContext(r.Context(), r.Method, address, nil)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	request.Header.Set("Origin", "https://"+watchHost)
	request.Header.Set("Referer", home)
	playlist := delivery.Extension(target.Path, address == p.playlist) == ".m3u8"
	if v := r.Header.Get("Range"); v != "" && !playlist {
		request.Header.Set("Range", v)
	}
	for _, c := range p.cookies {
		if target.Host == delivery.Host && c.Name == "domand_bid" {
			request.AddCookie(c)
		}
	}
	res, err := p.client.Do(request)
	if err != nil {
		if r.Context().Err() == nil {
			p.fail(w, http.StatusBadGateway, "配信サーバーと通信できませんでした")
		}
		return
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK && res.StatusCode != http.StatusPartialContent {
		status := http.StatusBadGateway
		if res.StatusCode == http.StatusForbidden {
			status = http.StatusForbidden
		}
		resource := "配信データ"
		if playlist {
			resource = "プレイリスト"
		}
		p.fail(w, status, fmt.Sprintf("%sを取得できませんでした (HTTP %d)", resource, res.StatusCode))
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	if playlist || strings.Contains(strings.ToLower(res.Header.Get("Content-Type")), "mpegurl") {
		p.servePlaylist(w, r, res, target)
		return
	}
	for _, k := range []string{"Content-Type", "Content-Length", "Content-Range", "Accept-Ranges"} {
		if v := res.Header.Get(k); v != "" {
			w.Header().Set(k, v)
		}
	}
	w.WriteHeader(res.StatusCode)
	if r.Method == http.MethodGet {
		io.Copy(w, res.Body)
	}
}

func (p *hlsRelay) servePlaylist(w http.ResponseWriter, r *http.Request, res *http.Response, target *url.URL) {
	w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
	if r.Method == http.MethodHead {
		return
	}
	const maxPlaylist = 2 << 20
	body, err := bounded.Read(res.Body, res.ContentLength, maxPlaylist)
	if err != nil || len(body) > maxPlaylist {
		p.fail(w, http.StatusBadGateway, "プレイリストを読み取れませんでした")
		return
	}
	modified, err := delivery.RewritePlaylist(string(body), target, p.playlistRouter())
	if err != nil {
		p.fail(w, http.StatusBadGateway, "配信プレイリストの形式に対応していません")
		return
	}
	w.Header().Set("Content-Length", strconv.Itoa(len(modified)))
	io.WriteString(w, modified)
}
