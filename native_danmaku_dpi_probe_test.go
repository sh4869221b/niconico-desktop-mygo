package main

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"reflect"
	"runtime"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestDanmakuDPIProbe(t *testing.T) {
	for _, mode := range []struct {
		name                                string
		left, right                         bool
		equalHook, fixedClock, reverse, pin bool
	}{
		{name: "original", right: true},
		{name: "control_pair"},
		{name: "equal_hooks", right: true, equalHook: true},
		{name: "equal_clock", right: true, fixedClock: true},
		{name: "matched", right: true, equalHook: true, fixedClock: true},
		{name: "matched_reverse", left: true, equalHook: true, fixedClock: true, reverse: true},
		{name: "matched_pinned", right: true, equalHook: true, fixedClock: true, pin: true},
	} {
		t.Run(mode.name, func(t *testing.T) {
			if mode.pin {
				runtime.LockOSThread()
				defer runtime.UnlockOSThread()
			}
			placements, pixels, prepared := 0, 0, 0
			for trial := 0; trial < 20; trial++ {
				cues := benchmarkCues(true, true)
				var a, b danmakuOverlay
				r := ui.Rect{W: 320, H: 180}
				var ms, frame int64
				makeView := func(d *danmakuOverlay, on bool) *ui.Tester {
					fn := func(c *ui.Context) {
						box := ui.Box(c).Size(r.W, r.H)
						d.draw(c, r, cues, ms)
						if on || mode.equalHook {
							rev := d.prewarm.revision
							box.DrawOver(func(p *ui.Painter, rr ui.Rect) {
								if on {
									d.prepareFrame(rr, p.Scale(), cues, ms, time.UnixMilli(frame), rev)
								}
							})
						}
					}
					if mode.fixedClock {
						return ui.NewTesterWith(fn, 450, 300, ui.TesterOptions{Now: time.Unix(1, 0)})
					}
					return ui.NewTester(fn, 450, 300)
				}
				x, y := makeView(&a, mode.left), makeView(&b, mode.right)
				for i, ts := range []int64{0, 16, 32, 50, 66, 83, 100, 150, 200, 800, 3000, 100, 125, 150, 200, 225, 250} {
					ms, frame = ts, int64(i)
					switch i {
					case 9:
						r.W = 380
					case 10:
						if mode.reverse {
							y.SetScale(1.5)
							x.SetScale(1.5)
						} else {
							x.SetScale(1.5)
							y.SetScale(1.5)
						}
					case 15:
						cues = cues[50:]
						a.cuesChanged, b.cuesChanged = true, true
					}
					if mode.reverse {
						y.Frame()
						x.Frame()
					} else {
						x.Frame()
						y.Frame()
					}
					ax, bx := x.Image(), y.Image()
					metrics := reflect.DeepEqual(a.active, b.active)
					raster := ax.Bounds() == bx.Bounds() && bytes.Equal(ax.Pix, bx.Pix)
					if !metrics {
						placements++
					}
					if !raster {
						pixels++
					}
					if len(a.prewarm.prepared)+len(b.prewarm.prepared) > 0 {
						prepared++
					}
					if !metrics || !raster {
						fmt.Printf("DPI probe %s trial=%d frame=%d ms=%d placement=%v raster=%v images=%v/%v hash=%x/%x scale=%g/%g active=%d/%d\n", mode.name, trial, i, ts, metrics, raster, ax.Bounds(), bx.Bounds(), sha256.Sum256(ax.Pix), sha256.Sum256(bx.Pix), a.prewarm.scale, b.prewarm.scale, len(a.active), len(b.active))
						for j := 0; j < min(len(a.active), len(b.active)); j++ {
							av, bv := a.active[j], b.active[j]
							if av != bv {
								fmt.Printf("  first placement difference j=%d box=%+v/%+v font=%g/%g sameBody=%v\n", j, av.commentBox, bv.commentBox, av.fontSize, bv.fontSize, av.body == bv.body)
								break
							}
						}
					}
				}
			}
			fmt.Printf("DPI probe summary %s placement_mismatches=%d raster_mismatches=%d prepared_frames=%d\n", mode.name, placements, pixels, prepared)
		})
	}
}
