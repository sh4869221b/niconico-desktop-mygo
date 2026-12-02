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
	"os"
	"path"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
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
	terminal    *hlsTerminalEvidence
}

func startHLS(ctx context.Context, source nativeSource) (string, *hlsRelay, error) {
	return startHLSObserved(ctx, source, false)
}

func startHLSObserved(ctx context.Context, source nativeSource, capture bool) (string, *hlsRelay, error) {
	u, err := url.Parse(source.playlist)
	if err != nil || !deliveryURL(u) {
		return "", nil, errors.New("invalid HLS address")
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return "", nil, err
	}
	p := &hlsRelay{host: ln.Addr().String(), playlist: u.String(), cookies: source.delivery, client: streamClient(nil)}
	if capture {
		p.terminal = &hlsTerminalEvidence{origin: time.Now(), drained: make(chan struct{}),
			fmp4Enabled: os.Getenv("MYGO_COMPARE_NATIVE_FMP4") == "1"}
	}
	if _, err := rand.Read(p.key[:]); err != nil {
		ln.Close()
		return "", nil, err
	}
	p.server = &http.Server{Handler: p, ReadHeaderTimeout: 3 * time.Second, WriteTimeout: 20 * time.Second, IdleTimeout: 20 * time.Second}
	go p.server.Serve(ln)
	context.AfterFunc(ctx, func() {
		p.terminal.observeStop()
		p.server.Close()
		if p.terminal != nil {
			p.terminal.serverStopped()
		}
	})
	return p.local(u), p, nil
}

func (p *hlsRelay) token(raw string) string {
	m := hmac.New(sha256.New, p.key[:])
	m.Write([]byte(raw))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

func (p *hlsRelay) local(u *url.URL) string {
	// The MAC authorizes only URLs seen in the upstream playlist and expires
	// when this playback closes. No credentials are passed to Media Foundation.
	raw := u.String()
	ext := path.Ext(u.Path)
	if p.isPlaylist(u) {
		ext = ".m3u8"
	}
	switch ext {
	case ".m3u8", ".mp4", ".m4s", ".ts", ".aac", ".cmfa", ".cmfv", ".key":
	default:
		ext = ".bin"
	}
	return "http://" + p.host + "/" + p.token(raw) + "/" + base64.RawURLEncoding.EncodeToString([]byte(raw)) + ext
}

func (p *hlsRelay) isPlaylist(u *url.URL) bool {
	return u.String() == p.playlist || strings.EqualFold(path.Ext(u.Path), ".m3u8")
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
	if !ok || err != nil || !hmac.Equal([]byte(token), []byte(p.token(string(raw)))) {
		http.NotFound(w, r)
		return
	}
	target, err := url.Parse(string(raw))
	if err != nil || !deliveryURL(target) {
		http.NotFound(w, r)
		return
	}
	request, err := http.NewRequestWithContext(r.Context(), r.Method, target.String(), nil)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	request.Header.Set("Origin", "https://"+watchHost)
	request.Header.Set("Referer", home)
	playlist := p.isPlaylist(target)
	if v := r.Header.Get("Range"); v != "" && !playlist {
		request.Header.Set("Range", v)
	}
	for _, c := range p.cookies {
		if target.Host == deliveryHost && c.Name == "domand_bid" {
			request.AddCookie(c)
		}
	}
	evidence := p.terminal
	var observation *hlsRequestObservation
	if evidence != nil {
		track := hlsTrackClass(target.Path)
		if playlist {
			track = "playlist"
		}
		observation = evidence.begin(r, track, request.Header.Get("Range"), token)
		if observation != nil {
			defer observation.finish()
		}
	}
	res, err := p.client.Do(request)
	if err != nil {
		if r.Context().Err() == nil {
			if observation != nil {
				observation.trace.Failure, observation.trace.DownstreamStatus = "upstream-transport", http.StatusBadGateway
			}
			evidence.update(func(s *hlsTerminalSnapshot) { s.TransportFailures++ })
			p.fail(w, http.StatusBadGateway, "配信サーバーと通信できませんでした")
		}
		return
	}
	defer res.Body.Close()
	if observation != nil {
		observation.headers(res)
	}
	if res.StatusCode != http.StatusOK && res.StatusCode != http.StatusPartialContent {
		evidence.update(func(s *hlsTerminalSnapshot) {
			s.RejectedResponses++
			s.LastRejectedStatus = res.StatusCode
		})
		status := http.StatusBadGateway
		if res.StatusCode == http.StatusForbidden {
			status = http.StatusForbidden
		}
		if observation != nil {
			observation.trace.Failure, observation.trace.DownstreamStatus = "upstream-status", status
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
		if observation != nil {
			observation.trace.Track, observation.trace.DownstreamStatus = "playlist", http.StatusOK
		}
		w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
		if r.Method == http.MethodHead {
			return
		}
		const maxPlaylist = 2 << 20
		body, err := io.ReadAll(io.LimitReader(res.Body, maxPlaylist+1))
		if err != nil || len(body) > maxPlaylist {
			if observation != nil {
				observation.trace.Failure, observation.trace.DownstreamStatus = "playlist-read", http.StatusBadGateway
			}
			evidence.update(func(s *hlsTerminalSnapshot) { s.PlaylistFailures++ })
			p.fail(w, http.StatusBadGateway, "プレイリストを読み取れませんでした")
			return
		}
		modified, err := rewriteHLS(string(body), target, p.local)
		if err != nil {
			if observation != nil {
				observation.trace.Failure, observation.trace.DownstreamStatus = "playlist-rewrite", http.StatusBadGateway
			}
			evidence.update(func(s *hlsTerminalSnapshot) { s.PlaylistFailures++ })
			p.fail(w, http.StatusBadGateway, "配信プレイリストの形式に対応していません")
			return
		}
		var extent hlsPlaylistExtent
		if evidence != nil {
			text := string(body)
			extent = summarizeHLSMedia(text)
			if evidence.fmp4Enabled && hlsSessionProtected(text) {
				evidence.mu.Lock()
				evidence.fmp4Protected = true
				evidence.mu.Unlock()
			}
			if extent.Segments > 0 {
				tokenize := func(ref string) string {
					u, err := target.Parse(ref)
					if err != nil || !deliveryURL(u) {
						return ""
					}
					return p.token(u.String())
				}
				refs := hlsCoverageRefs(text, extent, tokenize)
				var plan *fmp4Plan
				if evidence.fmp4Enabled {
					plan = new(hlsFMP4Plan(text, tokenize))
				}
				evidence.registerCoverage(token, extent, refs, plan)
			}
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(modified)))
		written, err := io.WriteString(w, modified)
		if observation != nil {
			observation.trace.BytesRead, observation.trace.BytesWritten = int64(len(body)), int64(written)
			if err != nil {
				observation.trace.Failure = "playlist-write"
			}
		}
		if err != nil {
			evidence.update(func(s *hlsTerminalSnapshot) { s.PlaylistFailures++ })
		} else if evidence != nil {
			evidence.playlist(extent)
		}
		return
	}
	for _, k := range []string{"Content-Type", "Content-Length", "Content-Range", "Accept-Ranges"} {
		if v := res.Header.Get(k); v != "" {
			w.Header().Set(k, v)
		}
	}
	w.WriteHeader(res.StatusCode)
	if observation != nil {
		observation.trace.DownstreamStatus = res.StatusCode
	}
	if r.Method == http.MethodGet {
		var dst io.Writer = w
		var src io.Reader = res.Body
		if observation != nil {
			observation.prepareFMP4(token, res)
			dst, src = hlsObservedWriter{dst, observation}, hlsObservedReader{src, observation}
		}
		n, err := io.Copy(dst, src)
		short := res.ContentLength >= 0 && n != res.ContentLength
		if err != nil || short {
			evidence.update(func(s *hlsTerminalSnapshot) { s.MediaCopyFailures++ })
		}
		if short && observation != nil {
			observation.trace.ShortCopyNS = new(evidence.stamp())
		}
		if err != nil && res.ContentLength < 0 && r.Context().Err() == nil {
			// Returning normally would finish an unknown-length downstream body
			// successfully even though the upstream transfer was interrupted.
			panic(http.ErrAbortHandler)
		}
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
