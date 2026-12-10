//go:build mygo_gstreamer_probe && ((linux && !android && (amd64 || arm64)) || (windows && amd64))

package main

import (
	"context"
	"image"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/video"
)

func gstreamerFixture(t *testing.T, ffmpeg string) http.Handler {
	t.Helper()
	dir := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	encode := func(track string, inputs, codec []string) {
		t.Helper()
		path := filepath.Join(dir, track)
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
		args := []string{"-hide_banner", "-nostdin", "-v", "error"}
		args = append(args, inputs...)
		args = append(args, codec...)
		args = append(args, "-f", "hls", "-hls_time", "1", "-hls_playlist_type", "vod",
			"-hls_segment_type", "fmp4", "-hls_flags", "independent_segments", "index.m3u8")
		cmd := exec.CommandContext(ctx, ffmpeg, args...)
		cmd.Dir = path
		cmd.Env = []string{"TMP=" + dir, "TEMP=" + dir, "TMPDIR=" + dir}
		if runtime.GOOS == "windows" {
			cmd.Env = append(cmd.Env, "SystemRoot="+os.Getenv("SystemRoot"), "WINDIR="+os.Getenv("WINDIR"))
		}
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("synthetic %s HLS encoding failed: %v: %s", track, err, out)
		}
	}
	encode("video", []string{"-f", "lavfi", "-i", "color=c=red:s=320x240:r=30:d=4",
		"-f", "lavfi", "-i", "color=c=blue:s=320x240:r=30:d=4", "-filter_complex", "concat=n=2:v=1:a=0"},
		[]string{"-an", "-c:v", "libx264", "-profile:v", "baseline", "-pix_fmt", "yuv420p", "-preset", "ultrafast",
			"-threads", "2", "-g", "30", "-keyint_min", "30", "-sc_threshold", "0"})
	encode("audio", []string{"-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000:duration=8"},
		[]string{"-vn", "-c:a", "aac", "-ac", "2", "-b:a", "96k"})

	const master = "#EXTM3U\n#EXT-X-VERSION:7\n" +
		"#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID=\"synthetic\",NAME=\"Synthetic\",DEFAULT=YES,AUTOSELECT=YES,URI=\"audio/index.m3u8\"\n" +
		"#EXT-X-STREAM-INF:BANDWIDTH=320000,RESOLUTION=320x240,CODECS=\"avc1.42c00d,mp4a.40.2\",AUDIO=\"synthetic\"\nvideo/index.m3u8\n"
	if err := os.WriteFile(filepath.Join(dir, "master.m3u8"), []byte(master), 0600); err != nil {
		t.Fatal(err)
	}
	return http.FileServer(http.Dir(dir))
}

func videoColor(img *image.RGBA, blue bool) bool {
	matches := 0
	for y := 0; y < img.Bounds().Dy(); y += 8 {
		for x := 0; x < img.Bounds().Dx(); x += 8 {
			c := img.RGBAAt(x, y)
			if blue && c.B > 170 && c.R < 60 && c.G < 60 || !blue && c.R > 170 && c.B < 60 && c.G < 60 {
				matches++
			}
		}
	}
	return matches >= 100
}

func TestGStreamerProbeRejectsNonFixtureURLs(t *testing.T) {
	for _, raw := range []string{"https://example.invalid/master.m3u8",
		"http://user:pass@127.0.0.1:1000/master.m3u8", "http://127.0.0.1:1000/master.m3u8?key=synthetic",
		"http://127.0.0.1/master.m3u8", "http://127.0.0.1:1000/other.m3u8", "http://127.0.0.1:1000/master.m3u8#other"} {
		if _, _, err := video.OpenGStreamerHLSProbe(raw); err == nil {
			t.Fatal("non-fixture URL admitted")
		}
	}
}

func runGStreamerFixtureChild(t *testing.T, ffmpeg string) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "-test.run", "^TestGStreamerSyntheticHLSNativeView$", "-test.v", "-test.timeout=46s")
	cmd.Dir = dir
	cmd.Env = []string{
		"TMP=" + dir, "TEMP=" + dir, "TMPDIR=" + dir,
		"GST_REGISTRY_1_0=" + filepath.Join(dir, "registry.bin"),
		"GST_REGISTRY_FORK=no", "GST_DEBUG=0", "GIO_USE_PROXY_RESOLVER=dummy",
		"NICONICO_MYGO_GST_TEST_FFMPEG=" + ffmpeg,
		"NICONICO_MYGO_GST_TEST_CHILD=1",
	}
	if runtime.GOOS == "windows" {
		root := os.Getenv("NICONICO_MYGO_GST_ROOT")
		if !filepath.IsAbs(root) {
			t.Fatal("set NICONICO_MYGO_GST_ROOT to an existing Windows x64 GStreamer installation")
		}
		ranks := "d3d11h264dec:512,mfaacdec:512"
		mode := os.Getenv("NICONICO_MYGO_GST_TEST_DECODERS")
		const softwareVideo = "avdec_h264:512,openh264dec:500,d3d11h264dec:0,d3d12h264dec:0,mfh264dec:0,nvh264dec:0,qsvh264dec:0"
		switch mode {
		case "", "native":
		case "software":
			ranks = softwareVideo + ",avdec_aac:512,faad:500,mfaacdec:0"
		case "mf-aac":
			ranks = softwareVideo + ",avdec_aac:0,faad:0,mfaacdec:512"
		default:
			t.Fatal("unknown Windows GStreamer decoder mode")
		}
		cmd.Env = append(cmd.Env,
			"SystemRoot="+os.Getenv("SystemRoot"), "WINDIR="+os.Getenv("WINDIR"),
			"NICONICO_MYGO_GST_ROOT="+root,
			"NICONICO_MYGO_GST_TEST_DECODERS="+mode,
			"GST_PLUGIN_SYSTEM_PATH_1_0="+filepath.Join(root, "lib", "gstreamer-1.0"),
			"GST_PLUGIN_FEATURE_RANK="+ranks,
		)
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("synthetic probe process: %v\n%s", err, out)
	}
	t.Log(strings.TrimSpace(string(out)))
}

func TestGStreamerSyntheticHLSNativeView(t *testing.T) {
	ffmpeg := os.Getenv("NICONICO_MYGO_GST_TEST_FFMPEG")
	if !filepath.IsAbs(ffmpeg) {
		t.Skip("set NICONICO_MYGO_GST_TEST_FFMPEG to the absolute path of an existing FFmpeg")
	}
	// Give GStreamer's native HTTP source a fresh process with no ambient
	// proxy, login token, plugin override, or user registry.
	if os.Getenv("NICONICO_MYGO_GST_TEST_CHILD") != "1" {
		runGStreamerFixtureChild(t, ffmpeg)
		return
	}
	version, plugins, err := video.InspectGStreamerProbe()
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("GStreamer runtime version=%s", version)
	for _, p := range plugins {
		t.Logf("plugin=%s registered=%t loaded=%t factory=%s present=%t",
			p.Plugin, p.Registered, p.Loaded, p.Factory, p.FactoryPresent)
	}
	files := gstreamerFixture(t, ffmpeg)
	var masterRequests, videoSegments, audioSegments atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/master.m3u8" {
			masterRequests.Add(1)
		}
		if strings.HasSuffix(r.URL.Path, ".m4s") {
			if strings.HasPrefix(r.URL.Path, "/video/") {
				videoSegments.Add(1)
			}
			if strings.HasPrefix(r.URL.Path, "/audio/") {
				audioSegments.Add(1)
			}
		}
		files.ServeHTTP(w, r)
	}))
	defer server.Close()
	s, snapshot, err := video.OpenGStreamerHLSProbe(server.URL + "/master.m3u8")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	_, cancel := context.WithCancel(context.Background())
	defer cancel()
	p := &playerWindow{native: &nativePlayer{stream: s, cancel: cancel, recorded: true, showComments: true}}
	n := p.native
	rows := []timedComment{{Body: "Synthetic marker at start", VposMs: 1000}, {Body: "Synthetic marker after seek", VposMs: 5250}}
	n.stagedComments = &nativeCommentData{rows: rows, cues: makeDanmakuCues(rows)}
	b := &browser{player: p, nativeVolume: 30, historyDisabled: true}
	b.applyNativeAudio(s)
	view := ui.NewTester(func(c *ui.Context) { b.drawPlayer(p, c) }, 960, 560)
	wait := func(label string, predicate func(video.GStreamerProbeSnapshot) bool) video.GStreamerProbeSnapshot {
		t.Helper()
		until := time.Now().Add(12 * time.Second)
		var last video.GStreamerProbeSnapshot
		for time.Now().Before(until) {
			view.Frame()
			if s.Err() != nil || n.stream == nil {
				t.Fatalf("%s: %v; %s; HTTP master/video/audio=%d/%d/%d", label, s.Err(), n.status, masterRequests.Load(), videoSegments.Load(), audioSegments.Load())
			}
			last = snapshot()
			if predicate(last) {
				return last
			}
			time.Sleep(25 * time.Millisecond)
		}
		t.Fatalf("%s timed out: ready=%t paused=%t duration=%v video=%v/%t audio=%v/%t factories=%v HTTP master/video/audio=%d/%d/%d",
			label, s.Ready(), s.Paused(), s.Duration(), last.VideoPTS, last.VideoOK, last.AudioPTS, last.AudioOK, last.Factories, masterRequests.Load(), videoSegments.Load(), audioSegments.Load())
		return last
	}
	initial := wait("separate HLS A/V ready", func(q video.GStreamerProbeSnapshot) bool {
		return s.Ready() && q.VideoOK && q.AudioOK && q.VideoPTS >= 350*time.Millisecond &&
			q.AudioPTS >= 350*time.Millisecond && videoColor(view.Image(), false)
	})
	w, h := s.Size()
	if w != 320 || h != 240 || initial.VideoMaxBuffers != 1 || !slices.Contains(initial.Factories, "hlsdemux2") ||
		!slices.Contains(initial.Factories, "appsink") || videoSegments.Load() == 0 || audioSegments.Load() == 0 ||
		len(n.allComments) != 2 || !view.HasText("Synthetic marker at start") {
		t.Fatalf("unexpected native scene, HLS track or buffer evidence: dimensions=%dx%d, snapshot=%+v, tracks=%d/%d",
			w, h, initial, videoSegments.Load(), audioSegments.Load())
	}
	if runtime.GOOS == "windows" {
		has := func(name string) bool { return slices.Contains(initial.Factories, name) }
		softwareVideo := has("avdec_h264") || has("openh264dec")
		softwareAudio := has("avdec_aac") || has("faad")
		t.Logf("actual graph d3d11h264dec=%t mfaacdec=%t", has("d3d11h264dec"), has("mfaacdec"))
		mode := os.Getenv("NICONICO_MYGO_GST_TEST_DECODERS")
		var expected bool
		switch mode {
		case "", "native":
			expected = has("d3d11h264dec") && has("mfaacdec") && !softwareVideo && !softwareAudio
		case "software":
			expected = softwareVideo && softwareAudio && !has("d3d11h264dec") && !has("mfaacdec")
		case "mf-aac":
			expected = softwareVideo && has("mfaacdec") && !has("d3d11h264dec") && !softwareAudio
		}
		if !expected {
			t.Fatalf("decoder selection did not match Windows mode %q: %v", mode, initial.Factories)
		}
	}
	if err := view.Click("一時停止"); err != nil {
		t.Fatal(err)
	}
	seek, ok := view.Find("再生位置")
	if !ok {
		t.Fatal("native seek slider missing")
	}
	view.ClickAt(seek.X+seek.W*0.66, seek.Y+seek.H/2)
	sought := wait("fresh paused video and audio after seek", func(q video.GStreamerProbeSnapshot) bool {
		return s.Paused() && q.VideoOK && q.AudioOK && q.VideoPTS >= 5*time.Second &&
			q.AudioPTS >= 5*time.Second && videoColor(view.Image(), true)
	})
	delta := sought.VideoPTS - sought.AudioPTS
	if delta < -150*time.Millisecond || delta > 150*time.Millisecond {
		t.Fatalf("decoded video/audio positions disagree after seek: video=%v audio=%v", sought.VideoPTS, sought.AudioPTS)
	}
	if err := view.Click("再生"); err != nil {
		t.Fatal(err)
	}
	wait("continued A/V playback", func(q video.GStreamerProbeSnapshot) bool {
		return !s.Paused() && q.VideoPTS > sought.VideoPTS+250*time.Millisecond && q.AudioPTS > sought.AudioPTS+250*time.Millisecond
	})
	wait("end of VOD", func(video.GStreamerProbeSnapshot) bool { return s.Ended() })
	p.stopNative()
	if q := snapshot(); p.native != nil || q.VideoOK || q.AudioOK || len(q.Factories) != 0 {
		t.Fatalf("pipeline still exposed after native player close: %+v", q)
	}
	t.Logf("separate HLS fragments video=%d audio=%d; appsink max=%d; decoded seek difference=%v; pipeline=%s",
		videoSegments.Load(), audioSegments.Load(), initial.VideoMaxBuffers, delta, strings.Join(initial.Factories, ","))
}
