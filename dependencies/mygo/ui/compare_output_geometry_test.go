//go:build mygo_compare_output

package ui

import (
	"testing"

	"github.com/egoist/mygo/compareoutput"
	"github.com/egoist/mygo/internal/gpu"
	"github.com/egoist/mygo/internal/scene"
)

func TestOutputGeometryFromContainPainterAndGPUBuilder(t *testing.T) {
	for _, tt := range []struct {
		name       string
		size       [2]int
		scale      float32
		pane       Rect // physical viewport-local pixels, before conversion to DIPs
		oldRejects bool
	}{
		{"96 DPI wide pane", [2]int{1044, 661}, 1, Rect{12, 86, 756, 510}, false},
		{"120 DPI pillarbox", [2]int{1366, 768}, 1.25, Rect{24, 100, 980, 440}, false},
		{"144 DPI roundoff", [2]int{1044, 661}, 1.5, Rect{12, 86, 756, 510}, true},
		{"168 DPI roundoff", [2]int{1044, 661}, 1.75, Rect{12, 86, 756, 510}, true},
		{"192 DPI compact", [2]int{800, 520}, 2, Rect{10, 60, 610, 360}, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var s scene.Scene
			s.Reset(tt.size[0], tt.size[1], scene.Color{})
			image := scene.NewImageRGBA(compareoutput.Width, compareoutput.Height, nil)
			image.Surface = &scene.Surface{Format: scene.SurfaceBGRA, Native: 1, NativeID: 1}
			bitmap := &Bitmap{img: image, w: image.W, h: image.H}
			p := Painter{s: &s, scale: tt.scale, opacity: 1}
			pane := Rect{tt.pane.X / tt.scale, tt.pane.Y / tt.scale, tt.pane.W / tt.scale, tt.pane.H / tt.scale}
			p.drawBitmap(bitmap, pane, Contain, [2]float32{}, [4]float32{}, false)
			var builder gpu.Builder
			builder.Build(&s, func(got *scene.Image) uintptr {
				if got != image || got.Surface != image.Surface {
					t.Fatal("draw substituted a different video surface")
				}
				return 1
			})
			if len(builder.Instances) != 1 || len(builder.Batches) != 1 || builder.Batches[0].Image != 1 {
				t.Fatalf("unexpected image instances: %v, %v", builder.Instances, builder.Batches)
			}
			in := builder.Instances[0]
			if oldRejects := in.UV != [4]float32{0, 0, 1, 1}; tt.oldRejects && !oldRejects {
				t.Fatalf("old exact UV test would pass: %.9g", in.UV)
			}
			t.Logf("viewport %v, scene scale %g, contain rect %v, UV %.9g", tt.size, tt.scale, in.Rect, in.UV)
			q := compareoutput.Quad{Rect: in.Rect, UV: in.UV, Transform0: in.Transform0,
				Transform1: in.Transform1, Transform2: in.Transform2, Clip: in.Clip,
				Radii: in.Radii, ClipRadii: in.ClipRadii, Opacity: in.Params[3]}
			projected, reason := compareoutput.Project(q, tt.size)
			if reason != "" {
				t.Fatalf("real contain geometry rejected: %s (%+v)", reason, projected)
			}
			sc := builder.Batches[0].Scissor
			bounds := compareoutput.Bounds{float64(sc.Left), float64(sc.Top), float64(sc.Right), float64(sc.Bottom)}
			if !projected.Markers[0].Inside(bounds) || !projected.Markers[1].Inside(bounds) {
				t.Fatalf("projected bands are outside the batch scissor: %+v", projected)
			}
		})
	}
}
