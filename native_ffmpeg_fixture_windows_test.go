//go:build mygo_measure58 && (amd64 || arm64)

package main

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
)

// TestFFmpegPlaybackFixture enters the regular native player with an
// isolated browser state. Only the upstream source/catalog come from fixtures.
func TestFFmpegPlaybackFixture(t *testing.T) {
	root := os.Getenv("MYGO_FFMPEG_FIXTURE_DIR")
	if root == "" {
		t.Skip("set MYGO_FFMPEG_FIXTURE_DIR to the generated synthetic media directory")
	}
	if !filepath.IsAbs(root) {
		t.Fatal("fixture directory must be absolute")
	}
	set := os.Getenv("MYGO_FFMPEG_FIXTURE_SET")
	if set != "" && set != "offset" {
		t.Fatal("fixture set must be unset or offset")
	}
	for _, q := range []string{"economy", "high"} {
		p := filepath.Join(root, set, q, "index.m3u8")
		if stat, err := os.Stat(p); err != nil || !stat.Mode().IsRegular() {
			t.Fatalf("generate the synthetic fixture first (%s)", q)
		}
	}
	backend := nativeBackendSettings{}
	if executable := os.Getenv("MYGO_FFMPEG_FIXTURE_EXECUTABLE"); executable != "" {
		backend = nativeBackendSettings{kind: nativeBackendFFmpeg, executable: executable}
		if err := backend.check(); err != nil {
			t.Fatal(err)
		}
	}
	var reachedPlayback bool
	mygo.App.SetName("Niconico Desktop MyGo - synthetic FFmpeg fixture")
	mygo.App.WhenReady(func() {
		files := http.NewFileTransport(http.Dir(root))
		b := &browser{
			playMode: nativePlayback, nativeQuality: qualityEconomy, nativeBackend: backend,
			historyDisabled: true, nativeVolume: 30, nativeDisplay: nativeDisplayPreferences{Danmaku: "show"},
		}
		b.nativeRelayResolver = func(ctx context.Context, _ screenRoute, _ *http.Cookie, q streamQuality, opaque bool) (nativeSource, string, *hlsRelay, error) {
			folder := "economy"
			if q == qualityHigh {
				folder = "high"
			}
			u := url.URL{Scheme: "https", Host: deliveryHost, Path: "/" + filepath.ToSlash(filepath.Join(set, folder, "index.m3u8"))}
			source := nativeSource{title: "合成 HLS • " + backend.name() + " • " + folder, playlist: u.String()}
			local, relay, err := startHLSRelay(ctx, source, opaque)
			if err == nil {
				relay.client.Transport = streamTransportFunc(func(r *http.Request) (*http.Response, error) {
					r = r.Clone(r.Context())
					r.URL = &url.URL{Scheme: "file", Path: r.URL.Path}
					return files.RoundTrip(r)
				})
			}
			return source, local, relay, err
		}
		b.catalog.http = &http.Client{Transport: streamTransportFunc(func(*http.Request) (*http.Response, error) {
			const metadata = `<nicovideo_thumb_response status="ok"><thumb><title>Synthetic HLS</title></thumb></nicovideo_thumb_response>`
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(metadata))}, nil
		})}
		route := routeFor(home + "watch/sm9")
		b.showPlayer(route.target, route, nativePlayback, "")
		p := b.player
		p.win.OnClosed(func() { mygo.App.Quit() })
		go func() {
			tick := time.NewTicker(100 * time.Millisecond)
			defer tick.Stop()
			var staged *nativePlayer
			for range tick.C {
				closed := false
				mygo.RunOnMain(func() {
					if b.player != p {
						closed = true
						return
					}
					n := p.native
					if n == nil || n.stream == nil {
						return
					}
					if staged != n && n.commentGeneration > 0 && !n.commentsLoading {
						var rows []timedComment
						delay := int64(0)
						if set == "offset" {
							delay = 250
						}
						for ms := int64(0); ms < 20_000; ms += 1000 {
							rows = append(rows, timedComment{Body: "合成タイミング", VposMs: ms + delay, Commands: []string{"ue"}})
						}
						n.stagedComments = &nativeCommentData{rows: rows, cues: makeDanmakuCues(rows)}
						staged = n
					}
					if n.stream.Position() > 250*time.Millisecond && !n.stream.Preparing() {
						reachedPlayback = true
					}
				})
				if closed {
					return
				}
			}
		}()
	})
	result := make(chan error)
	measure58Run <- result
	if err := <-result; err != nil {
		t.Fatal(err)
	}
	waitNativeFFmpegCleanup()
	if !reachedPlayback {
		t.Fatal("the fixture window closed before playback advanced")
	}
}
