package compareoutput

import "math"

const Width, Height = 1920, 1080
const MarkerLeft, MarkerWidth = 240, Width / 2

func MarkerRows() [2]int { return [2]int{972, 1039} }

// Quad is the data consumed by the D3D11 image shader. The clip is in
// viewport coordinates when Transform1.w is zero. Native handles are excluded.
type Quad struct {
	Rect       [4]float32 `json:"rect_xywh_px"`
	UV         [4]float32 `json:"uv_ltrb"`
	Transform0 [4]float32 `json:"transform0"`
	Transform1 [4]float32 `json:"transform1"`
	Transform2 [4]float32 `json:"transform2"`
	Clip       [4]float32 `json:"clip_xywh_px"`
	Radii      [4]float32 `json:"image_radii_px"`
	ClipRadii  [4]float32 `json:"clip_radii_px"`
	Opacity    float32    `json:"opacity"`
	ClipMask   bool       `json:"clip_mask"`
}

// Bounds are viewport-local left, top, right, and bottom pixel edges.
type Bounds [4]float64

func (b Bounds) Inside(outer Bounds) bool {
	return b[0] >= outer[0] && b[1] >= outer[1] && b[2] <= outer[2] && b[3] <= outer[3]
}

func (b Bounds) Intersects(other Bounds) bool {
	return b[0] < other[2] && b[2] > other[0] && b[1] < other[3] && b[3] > other[1]
}

type Projection struct {
	Video   [4]float64 `json:"video_rect_px"`
	Markers [2]Bounds  `json:"marker_rows_ltrb_px"`
}

// GeometryEvidence is a bounded summary for one synthetic draw. It keeps
// only dimensions and coordinates and can be encoded even for invalid input.
type GeometryEvidence struct {
	Viewport       [2]int     `json:"viewport_px"`
	SceneScale     *float32   `json:"scene_scale,omitempty"`
	Quad           *Quad      `json:"quad,omitempty"`
	NonFiniteQuad  bool       `json:"quad_non_finite,omitempty"`
	Projection     Projection `json:"projection"`
	DrawScissor    Bounds     `json:"draw_scissor_ltrb_px"`
	MarkerScissors [2]Bounds  `json:"marker_scissors_ltrb_px"`
	Covered        uint8      `json:"covered_marker_rows"`
	Count          int        `json:"count"`
}

func geometrySample(q Quad, p Projection, viewport [2]int, scale float32, sc Bounds, scissors [2]Bounds, covered uint8) GeometryEvidence {
	s := GeometryEvidence{Viewport: viewport, Projection: p, DrawScissor: sc,
		MarkerScissors: scissors, Covered: covered, Count: 1}
	if finite(scale) {
		s.SceneScale = &scale
	}
	if q.Finite() {
		s.Quad = &q
	} else {
		s.NonFiniteQuad = true
	}
	return s
}

func finite(v float32) bool {
	return !math.IsNaN(float64(v)) && !math.IsInf(float64(v), 0)
}

func (q Quad) Finite() bool {
	for _, p := range [...][4]float32{q.Rect, q.UV, q.Transform0, q.Transform1, q.Transform2, q.Clip, q.Radii, q.ClipRadii} {
		for _, v := range p {
			if !finite(v) {
				return false
			}
		}
	}
	return finite(q.Opacity)
}

// Project proves that both copied texel bands belong to this draw's
// source extent, unmasked image and analytic viewport clip. Coverage by
// the draw's actual dirty scissors is checked separately by the caller.
func Project(q Quad, viewport [2]int) (Projection, string) {
	var out Projection
	if !q.Finite() {
		return out, "quad-non-finite"
	}
	if viewport[0] <= 0 || viewport[1] <= 0 || q.Rect[2] <= 0 || q.Rect[3] <= 0 {
		return out, "quad-extent-invalid"
	}
	if q.Opacity <= 0 || q.Opacity > 1 {
		return out, "quad-opacity-invalid"
	}
	a, b := q.Transform0, q.Transform1
	if q.Transform2 != [4]float32{} {
		return out, "quad-projective"
	}
	if a[0] <= 0 || b[1] <= 0 || a[1] != 0 || b[0] != 0 ||
		(a[3] != 0 && a[3] != 1) ||
		(a[3] == 0 && (a[0] != 1 || b[1] != 1 || a[2] != 0 || b[2] != 0)) {
		return out, "quad-transform-unsupported"
	}
	u0, v0, u1, v1 := float64(q.UV[0]), float64(q.UV[1]), float64(q.UV[2]), float64(q.UV[3])
	// fitIn and the source-to-UV conversion round in float32. A one
	// millionth overhang is under 0.002 source texels for this fixture.
	// The original UV is still used to prove the interior band coverage.
	const tolerance = 0.000001
	if u0 < -tolerance || v0 < -tolerance || u1 > 1+tolerance || v1 > 1+tolerance || u0 >= u1 || v0 >= v1 {
		return out, "quad-uv-invalid"
	}
	out.Video = [4]float64{
		float64(a[0])*float64(q.Rect[0]) + float64(a[2]),
		float64(b[1])*float64(q.Rect[1]) + float64(b[2]),
		float64(a[0]) * float64(q.Rect[2]),
		float64(b[1]) * float64(q.Rect[3]),
	}
	x, y, w, h := out.Video[0], out.Video[1], out.Video[2], out.Video[3]
	extent := Bounds{0, 0, float64(viewport[0]), float64(viewport[1])}
	image := Bounds{x, y, x + w, y + h}
	clip := Bounds{float64(q.Clip[0]), float64(q.Clip[1]), float64(q.Clip[0]) + float64(q.Clip[2]), float64(q.Clip[1]) + float64(q.Clip[3])}
	if q.ClipMask || b[3] == 1 || b[3] == 2 {
		return out, "quad-clip-mask-unverified"
	}
	if b[3] != 0 || q.Clip[2] <= 0 || q.Clip[3] <= 0 {
		return out, "quad-clip-invalid"
	}
	const ul, ur = float64(MarkerLeft) / Width, float64(MarkerLeft+MarkerWidth) / Width
	for i, row := range MarkerRows() {
		vt, vb := float64(row)/Height, float64(row+1)/Height
		if ul < u0 || ur > u1 || vt < v0 || vb > v1 {
			return out, "marker-outside-uv"
		}
		projected := Bounds{x + w*(ul-u0)/(u1-u0), y + h*(vt-v0)/(v1-v0),
			x + w*(ur-u0)/(u1-u0), y + h*(vb-v0)/(v1-v0)}
		if !projected.Inside(extent) {
			return out, "marker-outside-viewport"
		}
		if !insideStraightPart(projected, image, q.Radii, float64(a[0]), float64(b[1])) {
			return out, "marker-outside-image-interior"
		}
		if !insideStraightPart(projected, clip, q.ClipRadii, 1, 1) {
			return out, "marker-outside-analytic-clip"
		}
		out.Markers[i] = projected
	}
	return out, ""
}

// Stay a pixel inside antialiased edges. With rounded corners, an entire
// horizontal or vertical central strip is sufficient without estimating
// the shader's coverage in a corner.
func insideStraightPart(b, outer Bounds, radii [4]float32, sx, sy float64) bool {
	var radius float64
	for _, r := range radii {
		if r < 0 {
			return false
		}
		radius = max(radius, float64(r))
	}
	inner := Bounds{outer[0] + 1, outer[1] + 1, outer[2] - 1, outer[3] - 1}
	return b.Inside(inner) &&
		((b[0] >= inner[0]+radius*sx && b[2] <= inner[2]-radius*sx) ||
			(b[1] >= inner[1]+radius*sy && b[3] <= inner[3]-radius*sy))
}
