//go:build mygo_gstreamer_probe && ((linux && !android && (amd64 || arm64)) || (windows && amd64))

package main

import (
	"context"
	"fmt"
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

func gstreamerFixtureSize() (int, int, int) {
	if os.Getenv("NICONICO_MYGO_GST_TEST_720P60") == "1" {
		return 1280, 720, 60
	}
	return 320, 240, 30
}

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
	width, height, rate := gstreamerFixtureSize()
	colorParams := fmt.Sprintf(":s=%dx%d:r=%d:d=4", width, height, rate)
	keyInterval := fmt.Sprint(rate)
	codec := "42c00d"
	if rate == 60 {
		codec = "42c020"
	}
	encode("video", []string{"-f", "lavfi", "-i", "color=c=red" + colorParams,
		"-f", "lavfi", "-i", "color=c=blue" + colorParams, "-filter_complex", "concat=n=2:v=1:a=0"},
		[]string{"-an", "-c:v", "libx264", "-profile:v", "baseline", "-pix_fmt", "yuv420p", "-preset", "ultrafast",
			"-threads", "2", "-g", keyInterval, "-keyint_min", keyInterval, "-sc_threshold", "0"})
	encode("audio", []string{"-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000:duration=8"},
		[]string{"-vn", "-c:a", "aac", "-ac", "2", "-b:a", "96k"})

	master := "#EXTM3U\n#EXT-X-VERSION:7\n" +
		"#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID=\"synthetic\",NAME=\"Synthetic\",DEFAULT=YES,AUTOSELECT=YES,URI=\"audio/index.m3u8\"\n" +
		fmt.Sprintf("#EXT-X-STREAM-INF:BANDWIDTH=320000,RESOLUTION=%dx%d,CODECS=\"avc1.%s,mp4a.40.2\",AUDIO=\"synthetic\"\nvideo/index.m3u8\n",
			width, height, codec)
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

func greenDanmaku(img *image.RGBA) bool {
	for y := 0; y < img.Bounds().Dy(); y += 2 {
		for x := 0; x < img.Bounds().Dx(); x += 2 {
			c := img.RGBAAt(x, y)
			if c.G > 180 && c.R < 60 && c.B < 60 {
				return true
			}
		}
	}
	return false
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

func TestGStreamerProbeUnsupportedGPUHostFailsWithoutFallback(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("non-Windows host check")
	}
	t.Setenv("NICONICO_MYGO_GST_TEST_DECODERS", "gpu-shared")
	p, observe, err := video.OpenGStreamerHLSProbe("http://127.0.0.1:12345/master.m3u8")
	if p != nil || observe != nil || err == nil || !strings.Contains(err.Error(), "requires Windows") {
		t.Fatalf("explicit GPU request did not fail before a CPU fallback: %v", err)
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
		"NICONICO_MYGO_GST_TEST_720P60=" + os.Getenv("NICONICO_MYGO_GST_TEST_720P60"),
		"NICONICO_MYGO_GST_TEST_LEGACY_SETTLE=" + os.Getenv("NICONICO_MYGO_GST_TEST_LEGACY_SETTLE"),
		"NICONICO_MYGO_GST_TEST_RENDERER=" + os.Getenv("NICONICO_MYGO_GST_TEST_RENDERER"),
		"NICONICO_MYGO_GST_TEST_DECODERS=" + os.Getenv("NICONICO_MYGO_GST_TEST_DECODERS"),
	}
	if runtime.GOOS == "windows" {
		root := os.Getenv("NICONICO_MYGO_GST_ROOT")
		if !filepath.IsAbs(root) {
			t.Fatal("set NICONICO_MYGO_GST_ROOT to an existing Windows x64 GStreamer installation")
		}
		ranks := "mfaacdec:512"
		mode := os.Getenv("NICONICO_MYGO_GST_TEST_DECODERS")
		const softwareVideo = "avdec_h264:512,openh264dec:500,d3d11h264dec:0,d3d12h264dec:0,mfh264dec:0,nvh264dec:0,qsvh264dec:0"
		switch mode {
		case "", "native", "gpu-shared":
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
	adapters, err := video.InspectGStreamerH264Adapters()
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("registered D3D11 H.264 factories=%d", len(adapters))
	for _, adapter := range adapters {
		t.Logf("D3D11 H.264 candidate=%s adapter-luid=%#x", adapter.Factory, adapter.AdapterLUID)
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
	rows := []timedComment{
		{Body: "Synthetic marker at start", VposMs: 200, Commands: []string{"ue", "green", "big"}},
		{Body: "Synthetic marker after seek", VposMs: 5000, Commands: []string{"ue", "green", "big"}},
	}
	n.stagedComments = &nativeCommentData{rows: rows, cues: makeDanmakuCues(rows)}
	b := &browser{player: p, nativeVolume: 30, historyDisabled: true}
	b.applyNativeAudio(s)
	started := time.Now()
	view := ui.NewTester(func(c *ui.Context) { b.drawPlayer(p, c) }, 960, 560)
	firstPaint := time.Since(started)
	painted := snapshot()
	var firstEligible, lastStartup video.GStreamerProbeSnapshot
	var maxStartupPaint time.Duration
	var startupPaints, eligiblePaints, redPaints, greenRedPaints int
	startup := true
	paint := view.GStreamerProbeFrame
	if os.Getenv("NICONICO_MYGO_GST_TEST_LEGACY_SETTLE") == "1" {
		paint = view.Frame
	}
	defer func() {
		t.Logf("startup observation first UI paint=%v video=%v/%t max UI paint=%v paints=%d first decoded PTS=%v/%t first qualifying video/audio=%v/%v qualifying paints=%d red=%d red+danmaku=%d",
			firstPaint, painted.VideoPTS, painted.VideoOK, maxStartupPaint, startupPaints, lastStartup.FirstVideoPTS, lastStartup.FirstVideoOK,
			firstEligible.VideoPTS, firstEligible.AudioPTS, eligiblePaints, redPaints, greenRedPaints)
	}()
	mode := os.Getenv("NICONICO_MYGO_GST_TEST_DECODERS")
	renderer := os.Getenv("NICONICO_MYGO_GST_TEST_RENDERER")
	if renderer != "" && renderer != "hardware" {
		t.Fatal("unknown GStreamer probe renderer")
	}
	hardware := renderer == "hardware" || runtime.GOOS == "windows" &&
		(mode == "" || mode == "native" || mode == "gpu-shared")
	var readerLUID int64
	var readerName string
	var reportedMissingOverlay bool
	hasColor := func(q video.GStreamerProbeSnapshot, blue bool) bool {
		luid := q.DecoderLUID
		if mode == "gpu-shared" {
			luid = q.ProducerLUID
		}
		img, name, actualLUID, err := gstProbeTestImage(view, hardware, luid)
		if err != nil {
			t.Fatalf("GStreamer probe drawing failed: %v", err)
		}
		readerName, readerLUID = name, actualLUID
		haveVideo, haveOverlay := videoColor(img, blue), greenDanmaku(img)
		if startup && haveVideo {
			redPaints++
			if haveOverlay {
				greenRedPaints++
			}
		}
		if haveVideo && !haveOverlay && !reportedMissingOverlay {
			reportedMissingOverlay = true
			t.Logf("video ready before overlay: video=%v play=%v comments=%d lanes=%d overlay-ms=%d viewport=%+v",
				q.VideoPTS, s.Position(), len(n.comments), len(n.danmaku.active), n.danmaku.last, n.commentViewport)
		}
		return haveVideo && haveOverlay
	}
	wait := func(label string, predicate func(video.GStreamerProbeSnapshot) bool) video.GStreamerProbeSnapshot {
		t.Helper()
		until := time.Now().Add(12 * time.Second)
		var last video.GStreamerProbeSnapshot
		for time.Now().Before(until) {
			start := time.Now()
			paint()
			if s.Err() != nil || n.stream == nil {
				t.Fatalf("%s: %v; %s; HTTP master/video/audio=%d/%d/%d", label, s.Err(), n.status, masterRequests.Load(), videoSegments.Load(), audioSegments.Load())
			}
			last = snapshot()
			if startup {
				startupPaints++
				maxStartupPaint = max(maxStartupPaint, time.Since(start))
				lastStartup = last
			}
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
		if !s.Ready() || !q.VideoOK || !q.AudioOK || q.VideoPTS < 350*time.Millisecond || q.AudioPTS < 350*time.Millisecond {
			return false
		}
		if eligiblePaints == 0 {
			firstEligible = q
		}
		eligiblePaints++
		return hasColor(q, false)
	})
	startup = false
	w, h := s.Size()
	width, height, _ := gstreamerFixtureSize()
	if w != width || h != height || initial.VideoMaxBuffers != 1 || !slices.Contains(initial.Factories, "hlsdemux2") ||
		!slices.Contains(initial.Factories, "appsink") || videoSegments.Load() == 0 || audioSegments.Load() == 0 ||
		len(n.allComments) != 2 || !view.HasText("Synthetic marker at start") {
		t.Fatalf("unexpected native scene, HLS track or buffer evidence: dimensions=%dx%d, snapshot=%+v, tracks=%d/%d",
			w, h, initial, videoSegments.Load(), audioSegments.Load())
	}
	if runtime.GOOS == "windows" {
		if err := verifyGStreamerProbePath(mode, initial, readerLUID); err != nil {
			t.Fatal(err)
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
			q.AudioPTS >= 5*time.Second && hasColor(q, true)
	})
	if runtime.GOOS == "windows" {
		if err := verifyGStreamerProbePath(mode, sought, readerLUID); err != nil {
			t.Fatal(err)
		}
	}
	delta := sought.VideoPTS - sought.AudioPTS
	if initial.VideoSegmentStart < 0 || initial.VideoSegmentStart >= time.Second ||
		sought.VideoSegmentStart < 5*time.Second || sought.VideoSegmentStart > sought.VideoPTS+35*time.Millisecond {
		t.Fatalf("paused accurate seek did not replace the video segment: before=%v after=%v video=%v",
			initial.VideoSegmentStart, sought.VideoSegmentStart, sought.VideoPTS)
	}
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
	t.Logf("video path size=%dx%d decoder=%q required-decoder=%q decoder-memory=%q decoder-luid=%#x producer-luid=%#x renderer=%q renderer-luid=%#x surface=%q CPU-frame-copies=%d GPU-BGRA-copies=%d GPU-writer-busy=%d seek-segment=%v",
		w, h, sought.DecoderFactory, sought.RequiredDecoder, sought.DecoderD3D11Memory, sought.DecoderLUID, sought.ProducerLUID, readerName, readerLUID,
		sought.SurfaceMemory, sought.CPUCopies, sought.GPUCopies, sought.GPUContention, sought.VideoSegmentStart)
}

func verifyGStreamerProbePath(mode string, q video.GStreamerProbeSnapshot, readerLUID int64) error {
	has := func(name string) bool { return slices.Contains(q.Factories, name) }
	softwareVideo := has("avdec_h264") || has("openh264dec")
	softwareAudio := has("avdec_aac") || has("faad")
	hasD3D11, mf := q.DecoderFactory != "", has("mfaacdec")
	d3d := hasD3D11 && q.RequiredDecoder != "" && q.DecoderFactory == q.RequiredDecoder && has(q.DecoderFactory)
	cpu := q.SurfaceMemory == "CPU-NV12" && q.CPUCopies > 0 && q.GPUCopies == 0
	var ok bool
	switch mode {
	case "", "native":
		ok = d3d && mf && !softwareVideo && !softwareAudio && cpu &&
			q.DecoderLUID != 0 && q.DecoderLUID == readerLUID &&
			(q.DecoderD3D11Memory == "SystemMemory" || q.DecoderD3D11Memory == "D3D11Memory")
	case "software":
		ok = softwareVideo && softwareAudio && !hasD3D11 && !mf && cpu
	case "mf-aac":
		ok = softwareVideo && mf && !hasD3D11 && !softwareAudio && cpu
	case "gpu-shared":
		ok = d3d && mf && !softwareVideo && !softwareAudio && has("d3d11convert") &&
			!has("d3d11upload") && !has("d3d11download") &&
			q.DecoderD3D11Memory == "D3D11Memory" && q.SurfaceMemory == "D3D11-shared-BGRA" &&
			q.CPUCopies == 0 && q.GPUCopies > 0 && q.DecoderLUID != 0 &&
			q.DecoderLUID == q.ProducerLUID && q.ProducerLUID == readerLUID
	}
	if !ok {
		return fmt.Errorf("GStreamer decoder or memory path mismatched Windows mode %q, renderer LUID %#x: %+v", mode, readerLUID, q)
	}
	return nil
}

func TestGStreamerGPUPathRejectsFallbackAndReadback(t *testing.T) {
	shared := video.GStreamerProbeSnapshot{
		Factories:      []string{"d3d11h264device2dec", "d3d11convert", "mfaacdec"},
		DecoderFactory: "d3d11h264device2dec", RequiredDecoder: "d3d11h264device2dec",
		DecoderLUID: 17, ProducerLUID: 17, DecoderD3D11Memory: "D3D11Memory",
		SurfaceMemory: "D3D11-shared-BGRA", GPUCopies: 4,
	}
	if err := verifyGStreamerProbePath("gpu-shared", shared, 17); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		edit func(*video.GStreamerProbeSnapshot)
	}{
		{"software decoder", func(q *video.GStreamerProbeSnapshot) {
			q.Factories = []string{"avdec_h264", "d3d11convert", "mfaacdec"}
		}},
		{"hidden upload", func(q *video.GStreamerProbeSnapshot) { q.Factories = append(q.Factories, "d3d11upload") }},
		{"CPU decoder memory", func(q *video.GStreamerProbeSnapshot) { q.DecoderD3D11Memory = "SystemMemory" }},
		{"CPU app copy", func(q *video.GStreamerProbeSnapshot) { q.CPUCopies = 1 }},
		{"no delivered GPU copy", func(q *video.GStreamerProbeSnapshot) { q.GPUCopies = 0 }},
		{"other producer adapter", func(q *video.GStreamerProbeSnapshot) { q.ProducerLUID = 19 }},
		{"unknown decoder adapter", func(q *video.GStreamerProbeSnapshot) { q.DecoderLUID = 0 }},
		{"different factory selected on the same adapter", func(q *video.GStreamerProbeSnapshot) {
			q.Factories = []string{"d3d11h264dec", "d3d11convert", "mfaacdec"}
			q.DecoderFactory = "d3d11h264dec"
		}},
		{"multiple live decoder instances", func(q *video.GStreamerProbeSnapshot) { q.DecoderFactory = "ambiguous" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			q := shared
			tc.edit(&q)
			if err := verifyGStreamerProbePath("gpu-shared", q, 17); err == nil {
				t.Fatal("incorrect path passed strict GPU mode")
			}
		})
	}
	if verifyGStreamerProbePath("gpu-shared", shared, 19) == nil {
		t.Fatal("a different rendering adapter passed strict GPU mode")
	}
	native := shared
	native.SurfaceMemory, native.CPUCopies, native.GPUCopies = "CPU-NV12", 4, 0
	if err := verifyGStreamerProbePath("native", native, 17); err != nil {
		t.Fatal(err)
	}
	if verifyGStreamerProbePath("gpu-shared", native, 17) == nil {
		t.Fatal("hardware decode with CPU transfer passed strict GPU-to-GPU mode")
	}
}
