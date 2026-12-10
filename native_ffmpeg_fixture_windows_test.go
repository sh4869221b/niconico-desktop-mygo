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
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/egoist/mygo"
)

// TestFFmpegPlaybackFixture enters the regular native player with an
// isolated browser state. Only the upstream source/catalog come from fixtures.
func TestFFmpegPlaybackFixture(t *testing.T) {
	testFFmpegPlaybackFixture(t, nil)
}

func testFFmpegPlaybackFixture(t *testing.T, guest *guestPlaybackFixture) {
	t.Helper()
	root := os.Getenv("MYGO_FFMPEG_FIXTURE_DIR")
	set := os.Getenv("MYGO_FFMPEG_FIXTURE_SET")
	duration := 20 * time.Second
	if guest == nil || guest.local {
		if root == "" {
			t.Skip("optional playback fixture requires MYGO_FFMPEG_FIXTURE_DIR")
		}
		if set != "" && set != "offset" && set != "silent" && !fixtureLongSet(set) {
			t.Fatal("fixture set must be unset, offset, silent, long, or long-offset")
		}
		if fixtureLongSet(set) {
			duration = 180 * time.Second
		}
		for _, q := range []string{"economy", "high"} {
			p := filepath.Join(root, set, q, "index.m3u8")
			if stat, err := os.Stat(p); err != nil || !stat.Mode().IsRegular() {
				t.Fatalf("generate the synthetic fixture first (%s)", q)
			}
		}
	} else {
		// A bounded guest run measures 5–15 s, then seeks near the end.
		duration = 90 * time.Second
		set = ""
	}
	backend := nativeBackendSettings{}
	if executable := os.Getenv("MYGO_FFMPEG_FIXTURE_EXECUTABLE"); executable != "" {
		backend = nativeBackendSettings{kind: nativeBackendFFmpeg, executable: executable}
		if err := backend.check(); err != nil {
			t.Fatal(err)
		}
	}
	mode := os.Getenv("MYGO_FFMPEG_FIXTURE_MODE")
	if mode != "" && mode != "end" && mode != "paused-close" && mode != "measure" && mode != "gpu-reject" && mode != "gpu-seek" && mode != "transport-seek" && mode != "transport-quality" && !fixtureAVMode(mode) {
		t.Fatal("fixture mode must be unset, end, paused-close, measure, gpu-reject, gpu-seek, transport-seek, transport-quality, avsync, or present-only")
	}
	if guest != nil {
		mode = "guest"
	}
	quality := qualityEconomy
	switch os.Getenv("MYGO_FFMPEG_FIXTURE_QUALITY") {
	case "", "economy":
	case "high":
		quality = qualityHigh
	default:
		t.Fatal("fixture quality must be economy or high")
	}
	gpu := configureGPUFixture(t, &backend, mode)
	probe := openFixtureAV(t, mode, set)
	if probe != nil {
		defer probe.stop()
	}
	if guest != nil {
		path := "mf-system-auto"
		queue := "unavailable"
		if backend.kind == nativeBackendFFmpeg {
			path, queue = "ffmpeg-cpu", "ffmpeg-wasapi"
			if guest.local && os.Getenv("MYGO_FFMPEG_FIXTURE_AUDIO_CLOCK") == "simulated" {
				queue = "ffmpeg-simulated"
			}
			if gpu != nil && gpu.required {
				path = "ffmpeg-d3d11va-required"
			}
		}
		t.Logf("stage=guest-mode decode_path=%s mf_hardware=unverified audio_queue=%s", path, queue)
	}
	var rejected, seekRequested, seekLanded bool
	var qualityOld *nativePlayer
	var qualityAt time.Duration
	var qualityLanded bool
	var resumePCMFrames, initialPCMFrames int64
	var hlsRequests, hlsSegments atomic.Int64
	var relaysMu sync.Mutex
	var relays []string
	var reachedPlayback, ended, requestedClose, closeSeen bool
	var runError error
	var measurement fixtureMeasurement
	var originalChildren map[uint32]string
	transport := func() string {
		return fmt.Sprintf("%s hls_requests=%d hls_media_segments=%d", gpu.transport(), hlsRequests.Load(), hlsSegments.Load())
	}
	finished := make(chan struct{})
	observerDone := make(chan struct{})
	mygo.App.SetName("Niconico Desktop MyGo - synthetic FFmpeg fixture")
	mygo.App.WhenReady(func() {
		if gpu != nil {
			gpu.arm()
		}
		if probe != nil {
			probe.arm()
		}
		files := http.NewFileTransport(http.Dir(root))
		b := &browser{
			playMode: nativePlayback, nativeQuality: quality, nativeBackend: backend,
			historyDisabled: true, nativeVolume: 30, nativeDisplay: nativeDisplayPreferences{Danmaku: "show"},
		}
		if guest != nil {
			b.nativeDisplay = nativeDisplayPreferences{Danmaku: "hide", HideComments: true}
		}
		b.nativeRelayResolver = func(ctx context.Context, route screenRoute, _ *http.Cookie, q streamQuality, opaque bool) (nativeSource, string, *hlsRelay, error) {
			if guest != nil && !guest.local {
				source, local, relay, err := resolveGuestFixture(ctx, route, q)
				if err != nil {
					t.Logf("stage=guest-resolve outcome=unavailable http_status=%s", guestHTTPError(err))
					return nativeSource{}, "", nil, errors.New("guest authorization unavailable")
				}
				guest.track = guestTrackKey(source.watch, q)
				// Keep titles and secondary metadata out of the guest arm.
				source.title = "公開動画・ゲスト比較"
				source.watch = watchData{}
				guest.traffic.watch(relay)
				relaysMu.Lock()
				relays = append(relays, relay.host)
				relaysMu.Unlock()
				return source, local, relay, nil
			}
			if guest != nil {
				opaque = true
				guest.track = "local-control"
			}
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
					hlsRequests.Add(1)
					if strings.HasSuffix(r.URL.Path, ".m4s") {
						hlsSegments.Add(1)
					}
					r = r.Clone(r.Context())
					r.URL = &url.URL{Scheme: "file", Path: r.URL.Path}
					return files.RoundTrip(r)
				})
			}
			if err == nil && guest != nil {
				guest.traffic.watch(relay)
			}
			return source, local, relay, err
		}
		b.catalog.http = &http.Client{Transport: streamTransportFunc(func(*http.Request) (*http.Response, error) {
			const metadata = `<nicovideo_thumb_response status="ok"><thumb><title>Synthetic HLS</title></thumb></nicovideo_thumb_response>`
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(metadata))}, nil
		})}
		id := "sm9"
		if guest != nil {
			id = guest.videoID
			guest.opened = time.Now()
		}
		route := routeFor(home + "watch/" + id)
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
			startupReport := time.Now().Add(3 * time.Second)
			var startupReported bool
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
							position, confirmed := n.stream.ConfirmedPosition()
							width, height := n.stream.Size()
							requestClose(fmt.Errorf("automation deadline: at=%v confirmed=%t size=%dx%d paused=%t comments=%d duration=%v ended=%t preparing=%t",
								position, confirmed, width, height, n.stream.Paused(), len(n.comments), n.stream.Duration(), n.stream.Ended(), n.stream.Preparing()))
						} else {
							requestClose(errors.New("automation deadline before player initialization"))
						}
						return
					}
					if n == nil || n.stream == nil {
						if mode != "" && n != nil && !n.loadingStream {
							if mode == "gpu-reject" && strings.Contains(n.status, "D3D11VA 必須") {
								rejected = true
								t.Log("stage=gpu-unavailable-explicit")
								requestClose(nil)
							} else if guest != nil {
								t.Log("stage=guest-result outcome=source-or-start-unavailable")
								requestClose(errors.New("guest source or decoder startup unavailable"))
							} else {
								requestClose(errors.New(n.status))
							}
						}
						return
					}
					if guest == nil && staged != n && n.commentGeneration > 0 && !n.commentsLoading {
						var rows []timedComment
						delay := int64(0)
						if set == "offset" || set == "long-offset" {
							delay = 250
						}
						for ms := int64(0); ms < duration.Milliseconds(); ms += 1000 {
							rows = append(rows, timedComment{Body: "合成タイミング", VposMs: ms + delay, Commands: []string{"ue"}})
						}
						n.stagedComments = &nativeCommentData{rows: rows, cues: makeDanmakuCues(rows)}
						staged = n
						// Like fetchNativeComments, request a frame after posting
						// metadata. A paused replacement may have finished drawing.
						p.win.Invalidate()
					}
					s := n.stream
					at := s.Position()
					if mode != "" && s.Err() != nil {
						err := s.Err()
						if guest != nil {
							t.Log("stage=guest-result outcome=decoder-error")
							err = errors.New("guest decoder failed")
						}
						requestClose(err)
						return
					}
					if !reachedPlayback && !startupReported && time.Now().After(startupReport) {
						startupReported = true
						rendered := gpu != nil && gpu.rendered
						t.Logf("stage=startup-ui-state position=%v ready=%t preparing=%t paused=%t renderer_seen=%t failed=%t",
							at, s.Ready(), s.Preparing(), s.Paused(), rendered, s.Err() != nil)
					}
					if !reachedPlayback && at > 250*time.Millisecond && !s.Preparing() {
						reachedPlayback = true
						t.Logf("stage=playback position=%v duration=%v", at, s.Duration())
					}
					if !ended && s.Ended() {
						ended = true
						t.Logf("stage=playback-ended position=%v duration=%v", at, s.Duration())
					}
					switch mode {
					case "guest":
						guest.tick(t, n, gpu, requestClose)
					case "gpu-reject":
						if reachedPlayback {
							requestClose(errors.New("GPU requirement was not enforced"))
						}
					case "gpu-seek", "transport-seek":
						const target = 11250 * time.Millisecond
						if !seekRequested && reachedPlayback && at >= 2*time.Second {
							seekRequested = true
							s.Pause()
							if gpu.split {
								var err error
								originalChildren, err = fixtureChildren()
								if err != nil {
									requestClose(err)
									return
								}
							}
							n.seek(target, "fixture-gpu")
							t.Logf("stage=fixture-seek-request target=%v", target)
						}
						if seekRequested && !seekLanded {
							position, known := s.ConfirmedPosition()
							if known && position >= target-50*time.Millisecond && position <= target+50*time.Millisecond && s.Paused() {
								seekLanded = true
								t.Logf("stage=fixture-seek-landed position=%v comment_cues=%d", position, len(n.comments))
								if len(n.comments) == 0 {
									requestClose(errors.New("synthetic comment cues were not installed"))
								} else if !gpu.split {
									requestClose(nil)
								} else if err := verifySplitReplacement(originalChildren); err != nil {
									requestClose(err)
								} else {
									resumePCMFrames = gpu.audioSubmitted()
									s.Play()
								}
							}
						}
						if seekLanded && gpu.split && !s.Paused() && at >= target+250*time.Millisecond {
							submitted := gpu.audioSubmitted() - resumePCMFrames
							t.Logf("stage=fixture-seek-resumed position=%v audio_submitted_frames=%d", at, submitted)
							requestClose(fixtureAudioSupply(submitted, 200*time.Millisecond))
						}
					case "transport-quality":
						if qualityOld == nil && reachedPlayback && at >= 2*time.Second {
							qualityOld, qualityAt = n, at
							s.Pause()
							var err error
							originalChildren, err = fixtureChildren()
							if err != nil {
								requestClose(err)
								return
							}
							next := qualityHigh
							if n.quality == qualityHigh {
								next = qualityEconomy
							}
							b.switchNativeQuality(p, n, next)
						}
						if qualityOld != nil && n != qualityOld && !qualityLanded {
							position, known := s.ConfirmedPosition()
							width, _ := s.Size()
							if known && width > 0 && len(n.comments) > 0 {
								wantWidth := 1280
								if n.quality == qualityEconomy {
									wantWidth = 640
								}
								if width != wantWidth || !s.Paused() || position < qualityAt-100*time.Millisecond || position > qualityAt+100*time.Millisecond {
									requestClose(fmt.Errorf("quality replacement lost position, pause, or size: %v width=%d paused=%t", position, width, s.Paused()))
									return
								}
								if err := verifySplitReplacement(originalChildren); err != nil {
									requestClose(err)
									return
								}
								qualityLanded = true
								t.Logf("stage=fixture-quality-landed position=%v width=%d comment_cues=%d", position, width, len(n.comments))
								resumePCMFrames = gpu.audioSubmitted()
								s.Play()
							}
						}
						if qualityLanded && !s.Paused() && at >= qualityAt+250*time.Millisecond {
							submitted := gpu.audioSubmitted() - resumePCMFrames
							t.Logf("stage=fixture-quality-resumed position=%v audio_submitted_frames=%d", at, submitted)
							requestClose(fixtureAudioSupply(submitted, 200*time.Millisecond))
						}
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
					case "avsync", "present-only":
						if fixtureLongSet(set) && !seekRequested && at >= 170*time.Second {
							s.Pause()
							var err error
							originalChildren, err = fixtureChildren()
							if err != nil {
								requestClose(err)
								return
							}
							seekRequested = true
							probe.seek()
							n.seek(fixtureAVSeekTarget, "fixture-avsync")
							t.Logf("stage=av-boundary-seek target=%v", fixtureAVSeekTarget)
						}
						if seekRequested && !seekLanded {
							position, known := s.ConfirmedPosition()
							if known && s.Paused() && position >= fixtureAVSeekTarget-50*time.Millisecond &&
								position <= fixtureAVSeekTarget+50*time.Millisecond {
								wantChildren := 1
								if gpu.split {
									wantChildren = 2
								}
								if err := verifyFixtureReplacement(originalChildren, wantChildren); err != nil {
									requestClose(err)
									return
								}
								seekLanded = true
								t.Logf("stage=av-boundary-seek-landed position=%v old_children_reaped=true", position)
								s.Play()
							}
						}
						if ended {
							requestClose(nil)
						}
					}
					if (mode == "measure" || probe != nil) && !measurement.written && at >= 5*time.Second {
						if gpu != nil && gpu.transport != nil && measurement.firstCPU == nil {
							t.Logf("stage=transport-start %s", transport())
							initialPCMFrames = gpu.audioSubmitted()
						}
						children, err := fixtureChildren()
						if err == nil {
							err = measurement.sample(at, children, t.Logf)
						}
						if measurement.written && gpu != nil && gpu.transport != nil {
							t.Logf("stage=transport-end %s", transport())
							if err == nil && (set == "offset" || set == "long-offset") {
								err = fixtureAudioSupply(gpu.audioSubmitted()-initialPCMFrames, 9*time.Second)
							}
						}
						if err != nil || (mode == "measure" && measurement.written) {
							requestClose(err)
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
	if mode == "gpu-reject" {
		if !rejected || reachedPlayback || gpu.proven.Load() != 0 {
			t.Fatal("strict D3D11VA did not fail explicitly")
		}
		return
	}
	if guest != nil {
		t.Logf("stage=guest-total %s", guest.traffic.totals())
		if !guest.measured || !guest.resumed || !ended {
			t.Fatal("guest comparison did not complete")
		}
	}
	if !reachedPlayback {
		t.Fatal("the fixture window closed before playback advanced")
	}
	if probe != nil {
		if !ended || !measurement.written || (fixtureLongSet(set) && !seekLanded) {
			t.Fatal("A/V unverified: incomplete playback, measurement window, or boundary seek")
		}
		if gpu.required && (gpu.proven.Load() == 0 || (seekLanded && gpu.proven.Load() < 2)) {
			t.Fatal("A/V unverified: one of the generations lacked D3D11VA proof")
		}
		if err := probe.report(); err != nil {
			t.Fatal(err)
		}
	}
	if gpu != nil && gpu.transport != nil {
		t.Logf("stage=transport-total %s", transport())
	}
	if gpu != nil && !gpu.rendered {
		t.Fatal("the rendering path was not observed")
	}
	if gpu != nil && gpu.required && gpu.proven.Load() == 0 {
		t.Fatal("no D3D11 hardware frame was verified")
	}
	if (mode == "gpu-seek" || mode == "transport-seek") && !seekLanded {
		t.Fatal("the paused seek did not land in the replacement generation")
	}
	if mode == "gpu-seek" && gpu.proven.Load() < 2 {
		t.Fatal("the initial and seek generations did not both verify D3D11VA")
	}
	if mode == "transport-quality" && (!qualityLanded || (gpu.required && gpu.proven.Load() < 2)) {
		t.Fatal("quality replacement did not restore playback and verify its requested decoder")
	}
}

// The fixture's FFmpeg paths submit stereo PCM at 48 kHz.
func fixtureAudioSupply(submitted int64, minimum time.Duration) error {
	if want := int64(minimum) * 48000 / int64(time.Second); submitted < want {
		return fmt.Errorf("audio sink accepted %d frames, expected at least %d", submitted, want)
	}
	return nil
}

func verifySplitReplacement(previous map[uint32]string) error {
	return verifyFixtureReplacement(previous, 2)
}

func verifyFixtureReplacement(previous map[uint32]string, want int) error {
	current, err := fixtureChildren()
	if err != nil {
		return err
	}
	if before, after := fixtureFFmpegChildren(previous), fixtureFFmpegChildren(current); before != want || after != want {
		return fmt.Errorf("decoder count before/after replacement=%d/%d, want %d each", before, after, want)
	}
	for pid, name := range previous {
		if name == "ffmpeg.exe" && current[pid] == name {
			return errors.New("a decoder from the old split generation is still alive")
		}
	}
	return nil
}
