//go:build mygo_danmaku_render

package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// Exercise the actual D3D11 builder, atlas uploads and shaders behind
// drawPlayer. Native atlas repacks can assign equal-sized glyphs different
// texture coordinates even in two runs of the reference executable. Compare
// glyphs, source texels and readbacks at identical texture coordinates and
// also measure the native draw against that second draw on each frame.
func TestDanmakuD3D11(t *testing.T) {
	for _, cfg := range []struct {
		name, kind          string
		step, burst, active int
	}{
		{"Normal", "Unique", 200, 0, 4537},
		{"Opening", "CJK", 40, 112, 42101},
		{"Dense", "Unique", 10, 0, 88655},
	} {
		t.Run(cfg.name, func(t *testing.T) {
			runtime.LockOSThread()
			defer runtime.UnlockOSThread()
			const width, height = 1280, 720
			renderer, err := ui.NewTestFrames(width, height)
			if err != nil {
				t.Fatal(err)
			}
			defer renderer.Release()
			t.Logf("D3D11 WARP=%t adapter=%q", renderer.Software(), renderer.Name())
			paired, err := ui.NewTestFrames(width, height)
			if err != nil {
				t.Fatal(err)
			}
			defer paired.Release()
			mask, color := ui.NewTestAtlas(1), ui.NewTestAtlas(4)
			w := replayCommentRequest(t, commentReplayJSON(1200, cfg.step, cfg.burst, cfg.kind))
			rows, err := nativeComments(t.Context(), w)
			if err != nil {
				t.Fatal(err)
			}
			stream, err := ui.NewVideoPlayer(danmakuTestVideo{image.NewRGBA(image.Rect(0, 0, 64, 36))})
			if err != nil {
				t.Fatal(err)
			}
			defer stream.Close()
			n := &nativePlayer{stream: stream, recorded: true, showComments: true,
				stagedComments: &nativeCommentData{rows: rows, cues: makeDanmakuCues(rows)}}
			p := &playerWindow{native: n}
			app := &browser{player: p}
			rec := ui.NewRecorder(func(c *ui.Context) { app.drawPlayer(p, c) }, ui.RecorderOptions{Width: width, Height: height})
			defer rec.Close()
			pix := make([]byte, width*height*4)
			check := make([]byte, len(pix))
			hash := sha256.New()
			active := 0
			var changed, worst int
			var rawFrames, rawChannels, rawWorst int
			stage, dir := os.Getenv("MYGO_TEST_ATLAS"), os.Getenv("MYGO_TEST_FRAMES")
			for i := 0; i <= 300; i++ {
				frame := rec.Frame(time.Duration(i) * time.Second / 60)
				if err := renderer.Draw(frame); err != nil {
					t.Fatalf("frame %d: %v", i, err)
				}
				if err := renderer.Read(pix, width, height); err != nil {
					t.Fatalf("frame %d: %v", i, err)
				}
				if dir != "" {
					path := filepath.Join(dir, fmt.Sprintf("frame-%d.bin", i))
					if stage == "deterministic" {
						if err := os.WriteFile(path, pix, 0600); err != nil {
							t.Fatal(err)
						}
					} else {
						ref, err := os.ReadFile(path)
						if err != nil {
							t.Fatal(err)
						}
						if !bytes.Equal(ref, pix) {
							rawFrames++
							channels, worstDiff := 0, 0
							for j, c := range ref {
								if pix[j] != c {
									channels++
									worstDiff = max(worstDiff, int(c)-int(pix[j]), int(pix[j])-int(c))
								}
							}
							rawChannels += channels
							rawWorst = max(rawWorst, worstDiff)
							if rawFrames <= 3 || i%60 == 0 {
								t.Logf("Native %s frame=%d count=%d worst=%d mask=%dx%d color=%dx%d", stage, i, channels, worstDiff, frame.MaskAtlas.W, frame.MaskAtlas.H, frame.ColorAtlas.W, frame.ColorAtlas.H)
							}
						}
					}
				}
				if i != 0 {
					active += len(n.danmaku.active)
				}
				// Pack in first-use order. Copy the actual texels, leaving
				// all geometry, styles, operations and draw order intact.
				fixed := *frame
				fixed.Glyphs = slices.Clone(frame.Glyphs)
				mask.Reset()
				color.Reset()
				fixed.MaskAtlas, fixed.ColorAtlas = mask, color
				seen := make(map[[5]uint16][2]uint16)
				for j := range fixed.Glyphs {
					g := &fixed.Glyphs[j]
					src, dst := frame.MaskAtlas, mask
					if g.Subpixel || g.Colored {
						src, dst = frame.ColorAtlas, color
					}
					key := [5]uint16{g.U, g.V, g.UW, g.VH, uint16(src.BPP)}
					at, found := seen[key]
					if !found {
						w, h := int(g.UW), int(g.VH)
						x, y, ok := dst.Alloc(w, h)
						for !ok && dst.Grow() {
							x, y, ok = dst.Alloc(w, h)
						}
						if !ok {
							t.Fatalf("test atlas full at frame %d", i)
						}
						stride := src.W * src.BPP
						data := src.Pix[int(g.V)*stride+int(g.U)*src.BPP:]
						dst.Put(x, y, w, h, data, stride)
						for row := range h {
							hash.Write(data[row*stride:][:w*src.BPP])
						}
						at = [2]uint16{uint16(x), uint16(y)}
						seen[key] = at
					}
					g.U, g.V = at[0], at[1]
				}
				if err := binary.Write(hash, binary.LittleEndian, fixed.Glyphs); err != nil {
					t.Fatal(err)
				}
				if err := paired.Draw(&fixed); err != nil {
					t.Fatal(err)
				}
				if err := paired.Read(check, width, height); err != nil {
					t.Fatal(err)
				}
				hash.Write(check)
				if !bytes.Equal(check, pix) {
					for j, c := range check {
						if c != pix[j] {
							changed++
							worst = max(worst, int(c)-int(pix[j]), int(pix[j])-int(c))
						}
					}
				}
				if i%60 == 0 {
					t.Logf("D3D11 %s through=%d active=%d digest=%x", cfg.name, i, active, hash.Sum(nil))
					hash.Reset()
				}
			}
			t.Logf("D3D11 %s native vs fixed packing: %d of %d channels differed, maximum delta %d/255",
				cfg.name, changed, len(pix)*301, worst)
			if dir != "" {
				t.Logf("Native %s frames=%d channels=%d worst=%d", stage, rawFrames, rawChannels, rawWorst)
			}
			if active != cfg.active {
				t.Fatalf("active total %d, want %d", active, cfg.active)
			}
		})
	}
}
