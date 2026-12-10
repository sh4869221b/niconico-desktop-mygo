//go:build mygo_measure58 && (amd64 || arm64)

package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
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
	if set != "" && set != "offset" && set != "silent" && set != "long" {
		t.Fatal("fixture set must be unset, offset, silent, or long")
	}
	duration := 20 * time.Second
	if set == "long" {
		duration = 180 * time.Second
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
	mode := os.Getenv("MYGO_FFMPEG_FIXTURE_MODE")
	if mode != "" && mode != "end" && mode != "paused-close" && mode != "measure" && mode != "avsync" && mode != "avsync-video" {
		t.Fatal("fixture mode must be unset, end, paused-close, measure, avsync, or avsync-video")
	}
	quality := qualityEconomy
	switch os.Getenv("MYGO_FFMPEG_FIXTURE_QUALITY") {
	case "", "economy":
	case "high":
		quality = qualityHigh
	default:
		t.Fatal("fixture quality must be economy or high")
	}
	probe := openFixtureAV(t, mode, set)
	if probe != nil {
		defer probe.stop()
	}
	var avSeeked bool
	var relaysMu sync.Mutex
	var relays []string
	var reachedPlayback, ended, requestedClose, closeSeen bool
	var runError error
	var measurement fixtureMeasurement
	finished := make(chan struct{})
	observerDone := make(chan struct{})
	mygo.App.SetName("Niconico Desktop MyGo - synthetic FFmpeg fixture")
	mygo.App.WhenReady(func() {
		if probe != nil {
			probe.arm()
		}
		files := http.NewFileTransport(http.Dir(root))
		b := &browser{
			playMode: nativePlayback, nativeQuality: quality, nativeBackend: backend,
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
				relaysMu.Lock()
				relays = append(relays, relay.host)
				relaysMu.Unlock()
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
		p.win.OnClose(func(*mygo.CloseEvent) {
			closeSeen = true
			t.Log("stage=close-entered")
		})
		p.win.OnClosed(func() {
			t.Log("stage=window-closed")
			close(finished)
			mygo.App.Quit()
		})
		go func() {
			tick := time.NewTicker(100 * time.Millisecond)
			defer tick.Stop()
			defer close(observerDone)
			deadline := time.Now().Add(duration + 40*time.Second)
			var staged *nativePlayer
			for {
				select {
				case <-finished:
					return
				case <-tick.C:
				}
				mygo.RunOnMain(func() {
					if b.player != p || requestedClose {
						return
					}
					requestClose := func(err error) {
						runError, requestedClose = err, true
						t.Logf("stage=close-requested mode=%s", mode)
						p.win.Close()
					}
					n := p.native
					if mode != "" && time.Now().After(deadline) {
						if n != nil && n.stream != nil {
							requestClose(fmt.Errorf("automation deadline: at=%v duration=%v ended=%t preparing=%t",
								n.stream.Position(), n.stream.Duration(), n.stream.Ended(), n.stream.Preparing()))
						} else {
							requestClose(errors.New("automation deadline before player initialization"))
						}
						return
					}
					if n == nil || n.stream == nil {
						if mode != "" && n != nil && !n.loadingStream {
							requestClose(errors.New(n.status))
						}
						return
					}
					if staged != n && n.commentGeneration > 0 && !n.commentsLoading {
						var rows []timedComment
						delay := int64(0)
						if set == "offset" {
							delay = 250
						}
						for ms := int64(0); ms < duration.Milliseconds(); ms += 1000 {
							rows = append(rows, timedComment{Body: "合成タイミング", VposMs: ms + delay, Commands: []string{"ue"}})
						}
						n.stagedComments = &nativeCommentData{rows: rows, cues: makeDanmakuCues(rows)}
						staged = n
					}
					s := n.stream
					at := s.Position()
					if !reachedPlayback && at > 250*time.Millisecond && !s.Preparing() {
						reachedPlayback = true
						t.Logf("stage=playback position=%v duration=%v", at, s.Duration())
					}
					if !ended && s.Ended() {
						ended = true
						t.Logf("stage=playback-ended position=%v duration=%v", at, s.Duration())
					}
					switch mode {
					case "end":
						if ended {
							if at < duration-500*time.Millisecond || at > duration+500*time.Millisecond {
								requestClose(fmt.Errorf("natural end at %v, expected close to %v", at, duration))
								return
							}
							children, err := fixtureChildren()
							if err != nil || fixtureFFmpegChildren(children) == 0 {
								requestClose(err)
							}
						}
					case "paused-close":
						if at >= 2*time.Second && !ended {
							children, err := fixtureChildren()
							if err != nil {
								requestClose(err)
								return
							}
							if backend.kind == nativeBackendFFmpeg && fixtureFFmpegChildren(children) == 0 {
								requestClose(errors.New("expected a live FFmpeg child before paused close"))
								return
							}
							s.Pause()
							t.Logf("stage=paused-for-close position=%v children=%d", at, fixtureFFmpegChildren(children))
							requestClose(nil)
						}
					case "avsync", "avsync-video":
						if set == "long" && !avSeeked && at >= 2400*time.Millisecond {
							const target = 176750 * time.Millisecond
							probe.seek(target)
							avSeeked = true
							t.Logf("stage=av-boundary-seek target=%v", target)
							n.seek(target, "fixture-avsync")
						}
						if (set == "long" && ended && avSeeked) || (set != "long" && at >= 10600*time.Millisecond) {
							requestClose(nil)
						}
					case "measure":
						if at >= 5*time.Second {
							children, err := fixtureChildren()
							if err == nil {
								err = measurement.sample(at, children, t.Logf)
							}
							if err != nil || measurement.written {
								requestClose(err)
							}
						}
					}
				})
			}
		}()
	})
	result := make(chan error)
	measure58Run <- result
	if err := <-result; err != nil {
		t.Fatal(err)
	}
	t.Log("stage=app-run-returned")
	select {
	case <-observerDone:
	case <-time.After(2 * time.Second):
		t.Fatal("app event loop returned without stopping the fixture observer")
	}
	if !waitNativeFFmpegCleanup() {
		t.Fatal("FFmpeg workers did not finish before the app cleanup deadline")
	}
	t.Log("stage=decoder-workers-drained")
	children, err := fixtureChildren()
	if err != nil {
		t.Fatal(err)
	}
	if count := fixtureFFmpegChildren(children); count != 0 {
		t.Fatalf("FFmpeg children still running after app shutdown: %d", count)
	}
	relaysMu.Lock()
	addresses := append([]string(nil), relays...)
	relaysMu.Unlock()
	for _, address := range addresses {
		deadline := time.Now().Add(2 * time.Second)
		for {
			conn, err := net.DialTimeout("tcp4", address, 50*time.Millisecond)
			if err != nil {
				const connectionRefused = syscall.Errno(10061)
				if errors.Is(err, connectionRefused) {
					break
				}
				t.Fatalf("could not verify the relay closed: %v", err)
			}
			conn.Close()
			if time.Now().After(deadline) {
				t.Fatal("the playback relay still accepts connections after shutdown")
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	if len(addresses) == 0 {
		t.Fatal("no fixture relay was observed")
	}
	t.Logf("stage=cleanup-confirmed ffmpeg_children=0 relays_closed=%d", len(addresses))
	if runError != nil {
		t.Fatal(runError)
	}
	if mode != "" && (!requestedClose || !closeSeen || (mode == "end" && !ended) || (mode == "measure" && !measurement.written)) {
		t.Fatal("automatic fixture did not reach its expected close phase")
	}
	if probe != nil {
		if err := probe.report(); err != nil {
			t.Fatal(err)
		}
	}
	if !reachedPlayback {
		t.Fatal("the fixture window closed before playback advanced")
	}
}
