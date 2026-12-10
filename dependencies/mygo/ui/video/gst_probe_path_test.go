//go:build mygo_gstreamer_probe && ((linux && !android && (amd64 || arm64)) || (windows && amd64))

package video

import (
	"slices"
	"testing"
	"time"
)

func TestGStreamerSharedProbeRequiresNativeFactories(t *testing.T) {
	factories, err := gstProbeRequiredFactories("windows", "gpu-shared")
	if err != nil {
		t.Fatal(err)
	}
	for _, required := range []string{"d3d11h264dec", "d3d11convert"} {
		if !slices.Contains(factories, required) {
			t.Fatalf("shared GPU mode does not require %s", required)
		}
	}
	if _, err := gstProbeRequiredFactories("linux", "gpu-shared"); err == nil {
		t.Fatal("shared GPU request on a non-Windows host would run the CPU path")
	}
}

func TestGStreamerProbeRejectsStaleSeekSample(t *testing.T) {
	const target = 2 * time.Second
	for _, tc := range []struct {
		name         string
		epoch        uint64
		pending      bool
		segment, pts time.Duration
		want         bool
	}{
		{"fresh", 2, false, target, target, true},
		{"old generation", 1, false, target, target, false},
		{"pending", 2, true, target, target, false},
		{"old sample after backward seek", 2, false, 0, 6 * time.Second, false},
		{"old sample after forward seek", 2, false, 0, time.Second, false},
		{"unknown segment", 2, false, -1, target, false},
		{"early PTS", 2, false, target, time.Second, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := probeValidSegment(tc.epoch, 2, tc.pending, target, tc.segment, tc.pts); got != tc.want {
				t.Fatalf("accepted=%t, want %t", got, tc.want)
			}
		})
	}
}
