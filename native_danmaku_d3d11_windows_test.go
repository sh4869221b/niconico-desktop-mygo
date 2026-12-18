//go:build mygo_danmaku_render

package main

import (
	"crypto/sha256"
	"encoding/binary"
	"image"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/sh4869221b/niconico-mygo-shared/mygo/ui"
)

type replayScene struct {
	name, kind          string
	step, burst, active int
	width, height       int
}

var renderScenes = []replayScene{
	{"Normal", "Unique", 200, 0, 4537, 1280, 720},
	{"Opening", "CJK", 40, 112, 42101, 1280, 720},
	{"Dense", "Unique", 10, 0, 88655, 1280, 720},
	{"DenseCJK", "CJK", 10, 0, 88655, 1280, 720},
	{"OpeningFullHD", "CJK", 40, 112, 42101, 1920, 1080},
	{"DenseFullHD", "CJK", 10, 0, 88655, 1920, 1080},
}

func recordPlayer(t *testing.T, cfg replayScene) (*nativePlayer, *ui.Recorder) {
	t.Helper()
	w := replayCommentRequest(t, commentReplayJSON(1200, cfg.step, cfg.burst, cfg.kind))
	rows, err := nativeComments(t.Context(), w)
	if err != nil {
		t.Fatal(err)
	}
	stream, err := ui.NewVideoPlayer(danmakuTestVideo{image.NewRGBA(image.Rect(0, 0, 64, 36))})
	if err != nil {
		t.Fatal(err)
	}

	n := &nativePlayer{stream: stream, recorded: true, showComments: true,
		stagedComments: &nativeCommentData{rows: rows, cues: makeDanmakuCues(rows)}}
	// The metadata worker releases commands after extracting cue styles.
	for i := range rows {
		rows[i].Commands = nil
	}
	p := &playerWindow{native: n}
	app := &browser{player: p}
	rec := ui.NewRecorder(func(c *ui.Context) { app.drawPlayer(p, c) }, ui.RecorderOptions{Width: cfg.width, Height: cfg.height})
	return n, rec
}

// Sample memory on separate replays. Stop-the-world collection and
// ReadMemStats should not affect the timed frames. Include the test
// response, player and both CPU-side atlas images, with no D3D device.
func TestDanmakuPlaybackHeap(t *testing.T) {
	for _, cfg := range renderScenes {
		t.Run(cfg.name, func(t *testing.T) {
			runtime.LockOSThread()
			defer runtime.UnlockOSThread()
			var start, sample runtime.MemStats
			runtime.GC()
			runtime.ReadMemStats(&start)
			n, rec := recordPlayer(t, cfg)
			defer n.stream.Close()
			defer rec.Close()
			var live [11]float64
			var beforeGC float64
			active := 0
			delta := func() float64 {
				runtime.ReadMemStats(&sample)
				return float64(int64(sample.HeapAlloc)-int64(start.HeapAlloc)) / (1 << 20)
			}
			for i := 0; i <= 300; i++ {
				rec.Frame(time.Duration(i) * time.Second / 60)
				if i > 0 {
					active += len(n.danmaku.active)
				}
				if i%30 == 0 {
					beforeGC = max(beforeGC, delta())
					runtime.GC()
					live[i/30] = delta()
				}
			}
			if active != cfg.active {
				t.Fatalf("active total %d, want %d", active, cfg.active)
			}
			t.Logf("heap-MiB %s pre-GC-max=%.2f post-GC-max=%.2f samples=%.2f", cfg.name, beforeGC, slices.Max(live[:]), live)
		})
	}
}

// Exercise the actual D3D11 builder, atlas uploads and shaders behind
// drawPlayer. Compare the natural texture contents separately from the
// final BGRA readbacks. Report submission and synchronous offscreen
// readback separately. Neither measures presentation to a real monitor.
func TestDanmakuD3D11(t *testing.T) {
	for _, cfg := range renderScenes {
		t.Run(cfg.name, func(t *testing.T) {
			runtime.LockOSThread()
			defer runtime.UnlockOSThread()
			width, height := cfg.width, cfg.height
			renderer, err := ui.NewTestFrames(width, height)
			if err != nil {
				t.Fatal(err)
			}
			defer renderer.Release()
			t.Logf("D3D11 WARP=%t adapter=%q", renderer.Software(), renderer.Name())
			n, rec := recordPlayer(t, cfg)
			defer n.stream.Close()
			defer rec.Close()
			pix := make([]byte, width*height*4)
			hash, source := sha256.New(), sha256.New()
			active := 0
			now := replayClock(t)
			var submitted, read [301]time.Duration
			for i := 0; i <= 300; i++ {
				start := now()
				frame := rec.Frame(time.Duration(i) * time.Second / 60)
				if err := renderer.Draw(frame); err != nil {
					t.Fatalf("frame %d: %v", i, err)
				}
				submitted[i] = now() - start
				if err := renderer.Read(pix, width, height); err != nil {
					t.Fatalf("frame %d: %v", i, err)
				}
				read[i] = now() - start
				if i != 0 {
					active += len(n.danmaku.active)
				}
				// Preserve frame boundaries, workload and texture dimensions,
				// including in the comparison using natural atlas placements.
				header := [...]uint32{uint32(i), uint32(len(n.danmaku.active)), uint32(len(frame.Glyphs)),
					uint32(frame.MaskAtlas.W), uint32(frame.MaskAtlas.H), uint32(frame.ColorAtlas.W), uint32(frame.ColorAtlas.H)}
				if err := binary.Write(source, binary.LittleEndian, header); err != nil {
					t.Fatal(err)
				}
				// Atlas coordinates can vary between runs of the same executable
				// when equal-sized rectangles are repacked in map iteration order.
				// Read their source pixels before omitting only the two coordinates.
				glyphs := slices.Clone(frame.Glyphs)
				for j := range glyphs {
					g := &glyphs[j]
					a := frame.MaskAtlas
					if g.Colored || g.Subpixel {
						a = frame.ColorAtlas
					}
					for y := 0; y < int(g.VH); y++ {
						pos := ((int(g.V)+y)*a.W + int(g.U)) * a.BPP
						source.Write(a.Pix[pos:][:int(g.UW)*a.BPP])
					}
					g.U, g.V = 0, 0
				}
				if err := binary.Write(source, binary.LittleEndian, glyphs); err != nil {
					t.Fatal(err)
				}
				hash.Write(pix)
				if i%60 == 0 {
					t.Logf("D3D11 %s through=%d active=%d source=%x digest=%x", cfg.name, i, active, source.Sum(nil), hash.Sum(nil))
					source.Reset()
					hash.Reset()
				}
			}
			if active != cfg.active {
				t.Fatalf("active total %d, want %d", active, cfg.active)
			}
			report := func(stage string, samples []time.Duration) {
				slices.Sort(samples[1:])
				ms := func(i int) float64 { return float64(samples[i]) / float64(time.Millisecond) }
				t.Logf("offscreen-ms %s %s first=%.3f p95=%.3f p99=%.3f max=%.3f",
					cfg.name, stage, ms(0), ms(285), ms(297), ms(300))
			}
			report("draw", submitted[:])
			report("read", read[:])
		})
	}
}
