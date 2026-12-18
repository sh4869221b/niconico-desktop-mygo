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
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/sh4869221b/niconico-mygo-shared/bounded"
)

func deliveryURL(u *url.URL) bool {
	return u != nil && u.Scheme == "https" && (u.Host == deliveryHost || u.Host == "asset.domand.nicovideo.jp" && (path.Ext(u.Path) == ".cmfa" || path.Ext(u.Path) == ".cmfv")) && u.User == nil && u.Fragment == "" && u.Opaque == "" &&
		strings.HasPrefix(u.Path, "/") && !strings.HasPrefix(u.Path, "//") && !strings.Contains(u.Path, "\\")
}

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
	if err != nil || !deliveryURL(u) {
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
		ext := path.Ext(u.Path)
		if raw == p.playlist || strings.EqualFold(ext, ".m3u8") {
			ext = ".m3u8"
		}
		switch ext {
		case ".m3u8", ".mp4", ".m4s", ".ts", ".aac", ".cmfa", ".cmfv", ".key":
		default:
			ext = ".bin"
		}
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

func (p *hlsRelay) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Host != p.host || (r.Method != http.MethodGet && r.Method != http.MethodHead) || r.URL.RawQuery != "" || len(r.URL.Path) > 16000 {
		http.NotFound(w, r)
		return
	}
	token, encoded, ok := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimSuffix(encoded, path.Ext(encoded)))
	if !ok || err != nil {
		http.NotFound(w, r)
		return
	}
	m := hmac.New(sha256.New, p.key[:])
	m.Write(raw)
	if !hmac.Equal([]byte(token), []byte(base64.RawURLEncoding.EncodeToString(m.Sum(nil)))) {
		http.NotFound(w, r)
		return
	}
	target, err := url.Parse(string(raw))
	if err != nil || !deliveryURL(target) {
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
	playlist := address == p.playlist || strings.EqualFold(path.Ext(target.Path), ".m3u8")
	if v := r.Header.Get("Range"); v != "" && !playlist {
		request.Header.Set("Range", v)
	}
	for _, c := range p.cookies {
		if target.Host == deliveryHost && c.Name == "domand_bid" {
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
		modified, err := rewriteHLS(string(body), target, p.playlistRouter())
		if err != nil {
			p.fail(w, http.StatusBadGateway, "配信プレイリストの形式に対応していません")
			return
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(modified)))
		io.WriteString(w, modified)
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

var hlsURI = regexp.MustCompile(`\bURI="([^"]+)"`)

func rewriteHLS(body string, base *url.URL, route func(*url.URL) string) (string, error) {
	if !strings.HasPrefix(body, "#EXTM3U") {
		return "", errors.New("not an HLS playlist")
	}
	lines := strings.Split(body, "\n")
	resolve := func(ref string) (string, error) {
		u, err := base.Parse(ref)
		if err != nil || !deliveryURL(u) {
			return "", errors.New("unsupported HLS playlist address")
		}
		return route(u), nil
	}
	for i, line := range lines {
		line = strings.TrimSpace(line)
		var err error
		switch {
		case strings.HasPrefix(line, "#EXT-X-DEFINE:") || strings.HasPrefix(line, "#EXT-X-CONTENT-STEERING:"):
			return "", errors.New("unsupported HLS indirection")
		case strings.HasPrefix(line, "#"):
			if !strings.Contains(line, `URI="`) {
				break
			}
			// URI attributes include alternate audio, init segments, and HLS keys.
			line = hlsURI.ReplaceAllStringFunc(line, func(s string) string {
				if err != nil {
					return ""
				}
				var u string
				u, err = resolve(s[5 : len(s)-1])
				return "URI=\"" + u + "\""
			})
		case line != "":
			line, err = resolve(line)
		}
		if err != nil {
			return "", err
		}
		lines[i] = line
	}
	return strings.Join(lines, "\n"), nil
}
