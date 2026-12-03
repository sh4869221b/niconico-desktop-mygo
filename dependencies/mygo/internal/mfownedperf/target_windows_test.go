//go:build amd64 && mygo_mfgpudiag && !mygo_measure58 && !mygo_measure60

package mfownedperf

import (
	"testing"
	"time"
)

func TestRealMeasurementScopesPresentAndTracksBufferBoundary(t *testing.T) {
	r := EnableReal()
	defer Disable()
	const target, other = 15, 16
	if r.BindWindow(0) || !r.BindWindow(target) || r.BindWindow(other) {
		t.Fatal("accepted missing or different target")
	}
	Buffering(true)
	r.Start(time.Now())
	PresentResult(other, Stamp(), true, 240, 120, false)
	PresentResult(target, Stamp(), true, 800, 600, true)
	Buffering(false)
	r.Finish(time.Now())
	Buffering(true)
	s := r.Summary()
	if s.Stages["present_s_ok"].Count != 1 || s.FramebufferWidth != 800 || !s.RendererHardware ||
		!s.BufferedAtStart || s.BufferedAtEnd || s.BufferEvents != 2 || s.Stages["mf_buffering_ended"].Count != 1 {
		t.Fatalf("wrong renderer scope or callback boundary: %+v", s)
	}
}
