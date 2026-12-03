//go:build mygo_compare_native_ui || (windows && amd64 && mygo_mfgpudiag)

package ui

import (
	"image"
	"testing"
	"time"

	"github.com/egoist/mygo/internal/scene"
)

type comparisonVideo struct{}

func (comparisonVideo) Rewind() error { return nil }

func (comparisonVideo) Next() (VideoFrame, error) {
	return VideoFrame{Image: image.NewRGBA(image.Rect(0, 0, 160, 90)), Duration: time.Minute}, nil
}

func TestComparisonPaintReadsTransformedClippedVideoOperation(t *testing.T) {
	video, err := NewVideoPlayer(comparisonVideo{})
	if err != nil {
		t.Fatal(err)
	}
	defer video.Close()
	var observed ComparisonPaintGeometry
	view := NewTester(func(c *Context) {
		Box(c).Absolute().Left(10).Top(10).Size(100, 60).Clip().Children(func() {
			v := Video(c, video).Absolute().Left(20).Top(-10).Size(160, 90).Fit(Contain).Translate(8, 4)
			v.ObserveComparisonPaint(video, func(geometry ComparisonPaintGeometry) { observed = geometry })
		})
	}, 200, 160)
	view.SetScale(1.25)
	if observed.Picture != (Rect{48, 13, 90, 75}) || observed.Box != observed.Picture ||
		observed.Framebuffer != [2]int{250, 200} || observed.Scale != 1.25 || observed.WindowScale != 1.25 {
		t.Fatalf("wrong framebuffer geometry: %+v", observed)
	}
	view.SetZoom(1.2)
	if observed.Framebuffer != [2]int{250, 200} || observed.Scale != 1.5 || observed.WindowScale != 1.25 {
		t.Fatalf("content zoom changed the framebuffer or window DPI scale: %+v", observed)
	}
}

func TestComparisonGeometryRejectsUnsupportedActiveClips(t *testing.T) {
	viewport := scene.Rect{W: 200, H: 160}
	target := scene.Rect{X: 10, Y: 10, W: 80, H: 90}
	clip := scene.Op{Kind: scene.OpPushClip, Rect: viewport, Transform: scene.Rotation(10)}
	if got := comparisonClipped(target, viewport, []scene.Op{clip}); !got.Empty() {
		t.Fatal("rotated clip was represented as an exact rectangle")
	}
	if got := comparisonClipped(target, viewport, []scene.Op{clip, {Kind: scene.OpPopClip}}); got != target {
		t.Fatal("closed sibling clip affected the receipt")
	}
	clip.Transform, clip.Radii = scene.Affine{}, scene.Uniform(12)
	if got := comparisonClipped(target, viewport, []scene.Op{clip}); !got.Empty() {
		t.Fatal("rounded corner that reaches the target was ignored")
	}
	clip.Image = &scene.Image{}
	if got := comparisonClipped(target, viewport, []scene.Op{clip}); !got.Empty() {
		t.Fatal("arbitrary alpha mask was treated as a rectangular clip")
	}
}

func TestComparisonPaintChildrenPopulateParentReceipt(t *testing.T) {
	video, err := NewVideoPlayer(comparisonVideo{})
	if err != nil {
		t.Fatal(err)
	}
	defer video.Close()
	var observed [3]ComparisonPaintGeometry
	var committed bool
	NewTester(func(c *Context) {
		root := Box(c).Fill()
		root.Children(func() {
			root.DrawOver(func(_ *Painter, _ Rect) {
				committed = observed[0].Picture.W > 0 && observed[1].Box.W > 0 && observed[2].Box.W > 0
			})
			Video(c, video).Absolute().Left(10).Top(10).Size(160, 90).
				ObserveComparisonPaint(video, func(g ComparisonPaintGeometry) { observed[0] = g })
			panel := Box(c).Absolute().Left(180).Top(10).Size(100, 200)
			panel.ObserveComparisonPaint(nil, func(g ComparisonPaintGeometry) { observed[1] = g })
			panel.Children(func() {
				Box(c).Absolute().Left(5).Top(10).Size(75, 160).Clip().
					ObserveComparisonPaint(nil, func(g ComparisonPaintGeometry) { observed[2] = g })
			})
		})
	}, 300, 240)
	if !committed {
		t.Fatalf("parent paint did not have all settled child geometry: %+v", observed)
	}
}
