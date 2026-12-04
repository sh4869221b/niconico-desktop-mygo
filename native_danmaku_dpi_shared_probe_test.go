package main

import (
	"bytes"
	"reflect"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestDanmakuDPISharedRendererProbe(t *testing.T) {
	cues := benchmarkCues(true, true)
	var control, candidate danmakuOverlay
	rect := ui.Rect{W: 320, H: 180}
	const halfWidth = 448
	var ms, viewFrame int64
	// Compare both sides within the same renderer. The integer-pixel
	// translation at either scale gives text the same subpixel origin.
	view := ui.NewTesterWith(func(c *ui.Context) {
		for i, overlay := range []*danmakuOverlay{&control, &candidate} {
			side := rect
			side.X = float32(i * halfWidth)
			box := ui.Box(c).Absolute().Left(side.X).Size(side.W, side.H)
			overlay.draw(c, side, cues, ms)
			revision := overlay.prewarm.revision
			box.DrawOver(func(p *ui.Painter, r ui.Rect) {
				if overlay == &candidate {
					overlay.prepareFrame(r, p.Scale(), cues, ms, time.UnixMilli(viewFrame), revision)
				}
			})
		}
	}, 2*halfWidth, 300, ui.TesterOptions{Now: time.Unix(1, 0)})
	preparedInPaint := false
	for i, at := range []int64{0, 16, 32, 50, 66, 83, 100, 150, 200, 800, 3000, 100, 125, 150, 200, 225, 250} {
		ms, viewFrame = at, int64(i)
		switch i {
		case 9:
			rect.W = 380
		case 10:
			view.SetScale(1.5)
		case 15:
			cues = cues[50:]
			control.cuesChanged, candidate.cuesChanged = true, true
		}
		view.Frame()
		if !reflect.DeepEqual(control.active, candidate.active) {
			t.Fatalf("comment placement or dimensions differ at frame %d, %d ms", i, at)
		}
		img := view.Image()
		rowWidth := img.Bounds().Dx() * 2 // Four bytes per pixel, half the width.
		for y := 0; y < img.Bounds().Dy(); y++ {
			row := img.Pix[y*img.Stride:]
			if !bytes.Equal(row[:rowWidth], row[rowWidth:2*rowWidth]) {
				t.Fatalf("raster differs at frame %d, %d ms, row %d", i, at, y)
			}
		}
		preparedInPaint = preparedInPaint || len(candidate.prewarm.prepared) > 0
	}
	if !preparedInPaint {
		t.Fatal("the real headless paint hook did not prepare any dimensions")
	}
}
