//go:build mygo_ffmpeg && mygo_measure58 && (amd64 || arm64)

package main

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// TestFFmpegPlaybackFixture opens the normal native player and its quality
// controls. Only resolution of the source is replaced with local HLS.
func TestFFmpegPlaybackFixture(t *testing.T) {
	base := os.Getenv("MYGO_FFMPEG_FIXTURE_BASE")
	if base == "" {
		t.Skip("interactive Windows fixture needs MYGO_FFMPEG_FIXTURE_BASE")
	}
	u, err := url.Parse(base)
	if err != nil || u.Scheme != "http" || u.Hostname() != "127.0.0.1" || u.Port() == "" ||
		u.User != nil || u.Fragment != "" || u.RawQuery != "" || u.Path != "" {
		t.Fatal("set MYGO_FFMPEG_FIXTURE_BASE to the loopback fixture origin")
	}

	original := resolveNativeStream
	defer func() { resolveNativeStream = original }()
	resolveNativeStream = func(_ context.Context, _ screenRoute, _ *http.Cookie, quality streamQuality) (nativeSource, string, *hlsRelay, error) {
		paths := [3]string{"/index.m3u8", "/economy/index.m3u8", "/high/index.m3u8"}
		source := nativeSource{title: "Local HLS / " + nativeVideoBackend}
		return source, u.ResolveReference(&url.URL{Path: paths[quality]}).String(), nil, nil
	}

	mygo.App.SetName("MyGo FFmpeg fixture")
	reachedPlayback := false
	mygo.App.WhenReady(func() {
		b := &browser{historyDisabled: true, nativeVolume: 30}
		b.catalog.http = &http.Client{Transport: requestFunc(func(*http.Request) (*http.Response, error) {
			const metadata = `<nicovideo_thumb_response status="ok"><thumb><title>Local HLS</title></thumb></nicovideo_thumb_response>`
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(metadata))}, nil
		})}
		p := &playerWindow{mode: nativePlayback}
		b.player = p
		p.win = mygo.NewWindow(mygo.WindowOptions{
			Title: "MyGo FFmpeg fixture", Width: 1060, Height: 700,
			Content: ui.View(func(c *ui.Context) {
				b.drawPlayer(p, c)
				if n := p.native; n != nil && n.stream != nil && n.stream.Position() > 250*time.Millisecond {
					reachedPlayback = true
				}
			}),
		})
		p.win.OnBlur(p.cancelNativeScrub)
		p.win.OnClosed(func() {
			p.stopNative()
			mygo.App.Quit()
		})
		b.loadNativePlayer(p, routeFor("synthetic-hls"))
	})

	result := make(chan error)
	measure58Run <- result
	if err := <-result; err != nil {
		t.Fatal(err)
	}
	if !reachedPlayback {
		t.Fatal("the window closed before the fixture began playing")
	}
}
