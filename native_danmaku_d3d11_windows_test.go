//go:build mygo_danmaku_render

package main

import (
	"bytes"
	"compress/flate"
	"crypto/sha256"
	"encoding/binary"
	"image"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// Exercise the actual D3D11 builder, atlas uploads and shaders behind
// drawPlayer. Hash only the pixels the renderer returned. WARP performs
// the same calls in software. Readback here is for parity, not timing.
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
			hash := sha256.New()
			active := 0
			path := filepath.Join(os.Getenv("MYGO_REPLAY_TMP"), cfg.name+".ref")
			var fw *flate.Writer
			var fr io.ReadCloser
			if os.Getenv("MYGO_REPLAY_ARM") == "base" {
				f, err := os.Create(path)
				if err != nil {
					t.Fatal(err)
				}
				defer f.Close()
				fw, err = flate.NewWriter(f, flate.BestSpeed)
				if err != nil {
					t.Fatal(err)
				}
				defer fw.Close()
			} else {
				f, err := os.Open(path)
				if err != nil {
					t.Fatal(err)
				}
				defer f.Close()
				fr = flate.NewReader(f)
				defer fr.Close()
			}
			ref := make([]byte, len(pix))
			mismatches, geometry, coverage := 0, 0, 0
			var meta [84]byte
			var refmeta [84]byte
			defer func() {
				t.Logf("Diagnostic %s frames=%d geometry=%d coverage=%d", cfg.name, mismatches, geometry, coverage)
			}()
			for i := 0; i <= 300; i++ {
				frame := rec.Frame(time.Duration(i) * time.Second / 60)
				if err := renderer.Draw(frame); err != nil {
					t.Fatalf("frame %d: %v", i, err)
				}
				if err := renderer.Read(pix, width, height); err != nil {
					t.Fatalf("frame %d: %v", i, err)
				}
				if i != 0 {
					active += len(n.danmaku.active)
				}
				a, b := frame.MaskAtlas, frame.ColorAtlas
				glyphs := slices.Clone(frame.Glyphs)
				bitmap := sha256.New()
				for j := range glyphs {
					g := &glyphs[j]
					atlas := a
					if g.Subpixel || g.Colored {
						atlas = b
					}
					for y := 0; y < int(g.VH); y++ {
						offset := ((int(g.V)+y)*atlas.W + int(g.U)) * atlas.BPP
						bitmap.Write(atlas.Pix[offset : offset+int(g.UW)*atlas.BPP])
					}
					g.U, g.V = 0, 0
				}
				geom := sha256.New()
				if err := binary.Write(geom, binary.LittleEndian, glyphs); err != nil {
					t.Fatal(err)
				}
				copy(meta[:32], geom.Sum(nil))
				copy(meta[32:64], bitmap.Sum(nil))
				for j, v := range []int{len(glyphs), a.W, a.H, b.W, b.H} {
					binary.LittleEndian.PutUint32(meta[64+j*4:], uint32(v))
				}
				if fw != nil {
					if _, err := fw.Write(meta[:]); err != nil {
						t.Fatal(err)
					}
					if _, err := fw.Write(pix); err != nil {
						t.Fatal(err)
					}
				} else {
					if _, err := io.ReadFull(fr, refmeta[:]); err != nil {
						t.Fatal(err)
					}
					if _, err := io.ReadFull(fr, ref); err != nil {
						t.Fatal(err)
					}
					diffGeometry := !bytes.Equal(refmeta[:32], meta[:32])
					diffCoverage := !bytes.Equal(refmeta[32:64], meta[32:64])
					if diffGeometry {
						geometry++
					}
					if diffCoverage {
						coverage++
					}
					if !bytes.Equal(ref, pix) {
						mismatches++
						if mismatches <= 5 || i%60 == 0 {
							box := image.Rectangle{}
							maxdiff, count := 0, 0
							for idx, value := range ref {
								if value != pix[idx] {
									x, y := idx/4%width, idx/4/width
									box = box.Union(image.Rect(x, y, x+1, y+1))
									count++
									maxdiff = max(maxdiff, int(value)-int(pix[idx]), int(pix[idx])-int(value))
								}
							}
							vals := func(m [84]byte) []uint32 {
								var out []uint32
								for j := range 5 {
									out = append(out, binary.LittleEndian.Uint32(m[64+j*4:]))
								}
								return out
							}
							t.Logf("Diagnostic %s frame=%d box=%v channels=%d maxdiff=%d geometry=%t coverage=%t dimensions=%v -> %v", cfg.name, i, box, count, maxdiff, diffGeometry, diffCoverage, vals(refmeta), vals(meta))
						}
					}
				}
				hash.Write(pix)
				if i%60 == 0 {
					t.Logf("D3D11 %s through=%d active=%d digest=%x", cfg.name, i, active, hash.Sum(nil))
					hash.Reset()
				}
			}
			if active != cfg.active {
				t.Fatalf("active total %d, want %d", active, cfg.active)
			}
		})
	}
}
