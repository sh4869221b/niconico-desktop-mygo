package compareoutput

import (
	"encoding/json"
	"math"
	"testing"
)

func testQuad() Quad {
	return Quad{Rect: [4]float32{12, 130, 756, 425}, UV: [4]float32{0, 0, 1, 1},
		Transform0: [4]float32{1, 0, 0, 0}, Transform1: [4]float32{0, 1, 0, 0},
		Clip: [4]float32{0, 0, 1044, 661}, Opacity: 1}
}

func TestProjectionUsesActualUVAndAxisTransform(t *testing.T) {
	q := testQuad()
	q.UV = [4]float32{0.08, 0.1, 0.78, 0.99}
	q.Transform0 = [4]float32{1.25, 0, 6.5, 1}
	q.Transform1 = [4]float32{0, 0.8, 3.25, 0}
	p, reason := Project(q, [2]int{1044, 661})
	if reason != "" {
		t.Fatal(reason)
	}
	if p.Video[0] != 21.5 || p.Video[2] != 945 || math.Abs(p.Video[1]-107.25) > 0.0001 {
		t.Fatalf("wrong transformed rect: %v", p.Video)
	}
	for i, band := range p.Markers {
		y := float64(MarkerRows()[i])
		u := float64(q.UV[0]) + (band[0]-p.Video[0])/p.Video[2]*(float64(q.UV[2])-float64(q.UV[0]))
		v := float64(q.UV[1]) + (band[1]-p.Video[1])/p.Video[3]*(float64(q.UV[3])-float64(q.UV[1]))
		if math.Abs(u*Width-MarkerLeft) > 1e-7 || math.Abs(v*Height-y) > 1e-7 {
			t.Fatalf("band %d maps to %g,%g, want %d,%g", i, u*Width, v*Height, MarkerLeft, y)
		}
	}
}

func TestProjectionRejectsInvalidOrUnprovenGeometry(t *testing.T) {
	for _, tt := range []struct {
		reason string
		change func(*Quad)
	}{
		{"quad-non-finite", func(q *Quad) { q.Rect[0] = float32(math.NaN()) }},
		{"quad-extent-invalid", func(q *Quad) { q.Rect[2] = -1 }},
		{"quad-opacity-invalid", func(q *Quad) { q.Opacity = 0 }},
		{"quad-projective", func(q *Quad) { q.Transform2[0] = 0.001 }},
		{"quad-transform-unsupported", func(q *Quad) { q.Transform0[0] = -1 }},
		{"quad-transform-unsupported", func(q *Quad) { q.Transform0[1] = 0.03 }},
		{"quad-transform-unsupported", func(q *Quad) { q.Transform0[2] = 5 }},
		{"quad-uv-invalid", func(q *Quad) { q.UV[2] = 1.001 }},
		{"quad-uv-invalid", func(q *Quad) { q.UV[0], q.UV[2] = 1, 0 }},
		{"marker-outside-uv", func(q *Quad) { q.UV[3] = 0.95 }},
		{"marker-outside-viewport", func(q *Quad) { q.Rect[0] += 800 }},
		{"quad-clip-mask-unverified", func(q *Quad) { q.Transform1[3], q.ClipMask = 2, true }},
		{"quad-clip-invalid", func(q *Quad) { q.Clip[2] = 0 }},
		{"marker-outside-analytic-clip", func(q *Quad) { q.Clip[3] = 530 }},
		{"marker-outside-image-interior", func(q *Quad) { q.Radii[0] = -8 }},
		{"marker-outside-image-interior", func(q *Quad) {
			q.Transform0 = [4]float32{1.25, 0, 0, 1}
			q.Radii = [4]float32{100, 100, 100, 100}
		}},
	} {
		t.Run(tt.reason, func(t *testing.T) {
			q := testQuad()
			tt.change(&q)
			if _, reason := Project(q, [2]int{1044, 661}); reason != tt.reason {
				t.Fatalf("got %q, want %q", reason, tt.reason)
			}
		})
	}
}

func TestMalformedGeometrySummaryRemainsJSON(t *testing.T) {
	q := testQuad()
	q.UV[2] = float32(math.Inf(1))
	p, _ := Project(q, [2]int{1044, 661})
	sample := geometrySample(q, p, [2]int{1044, 661}, float32(math.NaN()), Bounds{}, [2]Bounds{}, 0)
	if sample.Quad != nil || !sample.NonFiniteQuad || sample.SceneScale != nil {
		t.Fatalf("unexpected sample: %+v", sample)
	}
	if _, err := json.Marshal(sample); err != nil {
		t.Fatal(err)
	}
}
