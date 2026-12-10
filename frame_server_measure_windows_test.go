//go:build (amd64 || arm64) && mygo_frameserver && !mygo_measure58 && !mygo_measure60

package main

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/video"
)

var frameServerRun = make(chan chan error)

func TestMain(m *testing.M) {
	finished := make(chan int, 1)
	go func() { finished <- m.Run() }()
	select {
	case result := <-frameServerRun:
		result <- mygo.App.Run()
		os.Exit(<-finished)
	case code := <-finished:
		os.Exit(code)
	}
}

type frameServerAttempt struct {
	Quality          streamQuality
	RequestedSec     float64
	RequestedPaused  bool
	ReadyMS          float64
	FirstPositionSec float64
	Width, Height    int
	Paused           bool
	Failure          string
	begun            time.Time
}

type frameServerMark struct {
	AtMS        float64
	PositionSec float64
	Paused      bool
	Ready       bool
}

type frameServerMetrics struct {
	mu         sync.Mutex
	transfers  []video.FrameServerEvent
	startup    map[uint64]map[string]map[uint32]int
	gpu        map[uint64]*video.FrameServerGPUTrace
	viewStarts []time.Time
	viewCosts  []time.Duration
	attempts   []*frameServerAttempt
	marks      []frameServerMark
	closedAt   time.Time
}

func (m *frameServerMetrics) trace(e video.FrameServerEvent) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if e.GPU != nil {
		m.gpu[e.EngineID] = e.GPU
		return
	}
	if e.StartupStage == "" {
		m.transfers = append(m.transfers, e)
		return
	}
	byEngine := m.startup[e.EngineID]
	if byEngine == nil {
		byEngine = make(map[string]map[uint32]int)
		m.startup[e.EngineID] = byEngine
	}
	byValue := byEngine[e.StartupStage]
	if byValue == nil {
		byValue = make(map[uint32]int)
		byEngine[e.StartupStage] = byValue
	}
	byValue[e.StartupValue] += int(e.StartupCount)
}

func (m *frameServerMetrics) gpuSummary() map[uint64]video.FrameServerGPUSummary {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make(map[uint64]video.FrameServerGPUSummary, len(m.gpu))
	for id, trace := range m.gpu {
		out[id] = trace.Summary()
	}
	return out
}

func frameServerMS(d time.Duration) float64 { return float64(d) / float64(time.Millisecond) }

func frameServerTiming(samples []time.Duration) map[string]float64 {
	if len(samples) == 0 {
		return nil
	}
	slices.Sort(samples)
	return map[string]float64{"p95": frameServerMS(samples[(95*len(samples)-1)/100]), "max": frameServerMS(samples[len(samples)-1])}
}

func (m *frameServerMetrics) summary(mode, delay string, startupOnly bool) map[string]any {
	type engine struct {
		ID                                                                            uint64
		Success, Failed, ViewsDuringTransfers, PTSDuplicates, PTSAdvances, PTSRewinds int
		FirstPTSSec, LastPTSSec                                                       float64
		Width, Height                                                                 int
		Closed, ClosedBeforeNextTransfer                                              bool
		ShutdownAfterWindowMS                                                         *float64
		TransferMS, NativeTransferMS, KeyedMutexMS                                    map[string]float64
		total, native, mutex                                                          []time.Duration
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	var engines []*engine
	byID := map[uint64]*engine{}
	for _, e := range m.transfers {
		g := byID[e.EngineID]
		if g == nil {
			if len(engines) > 0 {
				previous := engines[len(engines)-1]
				previous.ClosedBeforeNextTransfer = previous.Closed
			}
			g = &engine{ID: e.EngineID}
			byID[e.EngineID] = g
			engines = append(engines, g)
		}
		if e.Closed {
			g.Closed = true
			if !m.closedAt.IsZero() && !e.At.Before(m.closedAt) {
				ms := frameServerMS(e.At.Sub(m.closedAt))
				g.ShutdownAfterWindowMS = &ms
			}
			continue
		}
		g.total = append(g.total, e.Elapsed)
		g.mutex = append(g.mutex, e.MutexElapsed)
		if e.NativeElapsed > 0 {
			g.native = append(g.native, e.NativeElapsed)
		}
		g.Width, g.Height = e.Width, e.Height
		before, _ := slices.BinarySearchFunc(m.viewStarts, e.At.Add(-e.Elapsed), time.Time.Compare)
		after, _ := slices.BinarySearchFunc(m.viewStarts, e.At, time.Time.Compare)
		if after > before {
			g.ViewsDuringTransfers += after - before
		}
		if !e.OK {
			g.Failed++
			continue
		}
		if g.Success == 0 {
			g.FirstPTSSec = e.PTS.Seconds()
		} else {
			switch {
			case e.PTS.Seconds() == g.LastPTSSec:
				g.PTSDuplicates++
			case e.PTS.Seconds() < g.LastPTSSec:
				g.PTSRewinds++
			default:
				g.PTSAdvances++
			}
		}
		g.Success++
		g.LastPTSSec = e.PTS.Seconds()
	}
	for _, e := range engines {
		e.TransferMS, e.NativeTransferMS, e.KeyedMutexMS = frameServerTiming(e.total), frameServerTiming(e.native), frameServerTiming(e.mutex)
	}
	var gaps []time.Duration
	for i := 1; i < len(m.viewStarts); i++ {
		gaps = append(gaps, m.viewStarts[i].Sub(m.viewStarts[i-1]))
	}
	return map[string]any{"mode": mode, "delay_ms": delay, "startup_only": startupOnly, "views": len(m.viewStarts),
		"view_gap_ms": frameServerTiming(gaps), "view_build_ms": frameServerTiming(m.viewCosts),
		"attempts": m.attempts, "engines": engines, "input_marks": m.marks, "startup": m.startup}
}

func TestFrameServerNativePlayer(t *testing.T) {
	gpuMode := os.Getenv("MYGO_FRAME_GPU")
	gpuProbe := os.Getenv("MYGO_FRAME_GPU_PROBE")
	if gpuMode != "" && gpuMode != "observe" && gpuMode != "required" {
		t.Fatal("set MYGO_FRAME_GPU to observe or required")
	}
	if gpuProbe != "" && (gpuMode != "observe" || gpuProbe != "first-readback") {
		t.Fatal("MYGO_FRAME_GPU_PROBE=first-readback requires MYGO_FRAME_GPU=observe")
	}
	compare := os.Getenv("MYGO_FRAME_COMPARE_10S") == "1"
	startupOnly := os.Getenv("MYGO_FRAME_STARTUP_ONLY") == "1"
	if compare && (startupOnly || gpuMode != "observe") {
		t.Fatal("10-second comparison requires normal UI and MYGO_FRAME_GPU=observe")
	}
	low, high := os.Getenv("MYGO_FRAME_LOW_URL"), os.Getenv("MYGO_FRAME_HIGH_URL")
	if compare && low == "" {
		low = high // A comparison trial opens only the specified 720p stream.
	}
	if low == "" && high == "" {
		if gpuMode != "" {
			t.Fatal("GPU diagnostics require the synthetic loopback media URLs")
		}
		t.Skip("set MYGO_FRAME_LOW_URL and MYGO_FRAME_HIGH_URL to synthetic loopback media")
	}
	for _, raw := range []string{low, high} {
		u, err := url.Parse(raw)
		if err != nil || u.Scheme != "http" || u.Hostname() != "127.0.0.1" || u.Port() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			t.Fatal("fixture URLs must use http://127.0.0.1:<port>/")
		}
	}
	if low == high && !compare {
		t.Fatal("use two resolutions for the fixture")
	}
	mode := os.Getenv("MYGO_FRAME_SERVER")
	if mode != "baseline" && mode != "independent" {
		t.Fatal("set MYGO_FRAME_SERVER to baseline or independent")
	}
	metrics := frameServerMetrics{
		startup: make(map[uint64]map[string]map[uint32]int),
		gpu:     make(map[uint64]*video.FrameServerGPUTrace),
	}
	video.SetFrameServerTrace(metrics.trace)
	defer video.SetFrameServerTrace(nil)
	defer func() { frameServerFixture = nil }()

	profile := filepath.Join(t.TempDir(), "playback.json")
	rows := make([]timedComment, 0, 600)
	for second := 0; second < 1800; second += 3 {
		rows = append(rows, timedComment{Body: fmt.Sprintf("合成コメント  %02d:%02d", second/60, second%60), VposMs: int64(second) * 1000})
	}
	var gpuRun string
	if gpuMode != "" {
		gpuRun = rand.Text()
		fmt.Printf("mf-gpu start run=%s pid=%d mode=%s policy=%s\n", gpuRun, os.Getpid(), mode, gpuMode)
	}
	var attempt *frameServerAttempt
	var closing, reached10s bool
	frameServerFixture = func(b *browser, p *playerWindow, n *nativePlayer) {
		n.loadingStream, n.recorded = false, true
		n.stagedComments = &nativeCommentData{rows: rows, cues: makeDanmakuCues(rows)}
		attempt = &frameServerAttempt{Quality: n.quality, RequestedSec: n.startAt.Seconds(), RequestedPaused: n.pauseRequested, begun: time.Now()}
		metrics.attempts = append(metrics.attempts, attempt)
		local := high
		if n.quality == qualityEconomy {
			local = low
		}
		_ = b.openNativeStream(p, n, local, "Frame Server synthetic fixture")
		p.win.Invalidate()
	}

	mygo.App.SetName("MyGo Frame Server experiment")
	mygo.App.WhenReady(func() {
		p := &playerWindow{}
		b := &browser{player: p, playbackPath: profile, nativeVolume: 40, nativeDisplay: nativeDisplayPreferences{Danmaku: "show"}}
		p.win = mygo.NewWindow(mygo.WindowOptions{Title: "Frame Server synthetic fixture", Width: 1000, Height: 700,
			Content: ui.View(func(c *ui.Context) {
				if p.native == nil {
					return
				}
				now := time.Now()
				metrics.viewStarts = append(metrics.viewStarts, now)
				n := p.native
				// For these A/B trials both modes receive the same UI heartbeat.
				c.After(time.Second / 60)
				if s := n.stream; s != nil {
					ready := s.Ready() && !s.Preparing()
					if ready && attempt.Width == 0 {
						attempt.ReadyMS = frameServerMS(now.Sub(attempt.begun))
						attempt.FirstPositionSec = s.Position().Seconds()
						attempt.Width, attempt.Height = s.Size()
						attempt.Paused = s.Paused()
					}
					if compare && ready && s.Position() >= 10*time.Second {
						reached10s = true
					}
					if c.Shortcut(0, ui.KeyF8) && !c.ShortcutRepeated() {
						metrics.marks = append(metrics.marks, frameServerMark{AtMS: frameServerMS(now.Sub(metrics.viewStarts[0])),
							PositionSec: s.Position().Seconds(), Paused: s.Paused(), Ready: ready})
					}
				}
				b.drawPlayer(p, c)
				if n.stream == nil && n.status != "" {
					attempt.Failure = n.status
				}
				metrics.viewCosts = append(metrics.viewCosts, time.Since(now))
				if !closing && (startupOnly && attempt.Width > 0 || compare && reached10s || (startupOnly || compare) && attempt.Failure != "") {
					closing = true
					go p.win.Close()
				}
			})})
		p.win.OnBlur(p.cancelNativeScrub)
		p.win.OnClosed(func() {
			metrics.closedAt = time.Now()
			p.stopNative()
			mygo.App.Quit()
		})
		b.loadNativePlayerQuality(p, screenRoute{}, qualityAuto, nil)
	})
	result := make(chan error)
	frameServerRun <- result
	if err := <-result; err != nil {
		t.Fatal(err)
	}
	// Shutdown does not run on the UI thread in independent mode.
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		metrics.mu.Lock()
		closed := 0
		for _, e := range metrics.transfers {
			if e.Closed {
				closed++
			}
		}
		metrics.mu.Unlock()
		if closed >= len(metrics.attempts) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	out, err := json.Marshal(metrics.summary(mode, os.Getenv("MYGO_FRAME_DELAY_MS"), startupOnly))
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("frame-server summary %s", out)
	if gpuMode != "" {
		startupOK := len(metrics.attempts) > 0
		for _, a := range metrics.attempts {
			startupOK = startupOK && a.Width > 0 && a.Height > 0 && a.Failure == ""
		}
		gpu := metrics.gpuSummary()
		closed := make(map[uint64]bool, len(gpu))
		metrics.mu.Lock()
		for _, e := range metrics.transfers {
			if e.Closed {
				closed[e.EngineID] = true
			}
		}
		metrics.mu.Unlock()
		out, err := json.Marshal(map[string]any{
			"run": gpuRun, "pid": os.Getpid(), "mode": mode, "policy": gpuMode, "startup_only": startupOnly,
			"startup_ok": startupOK, "closed_engines": closed, "engines": gpu, "startup_probe": gpuProbe,
			"reached_10s": reached10s,
		})
		if err != nil {
			t.Fatal(err)
		}
		fmt.Printf("mf-gpu summary %s\n", out)
	}
	if len(metrics.attempts) == 0 {
		t.Fatal("native player did not attempt to start")
	}
	if compare && !reached10s {
		t.Error("normal UI did not reach 10 seconds")
	}
	for i, attempt := range metrics.attempts {
		if attempt.Width == 0 || attempt.Height == 0 || attempt.Failure != "" {
			t.Errorf("attempt %d did not present its initial picture: %s", i+1, attempt.Failure)
		}
	}
}
