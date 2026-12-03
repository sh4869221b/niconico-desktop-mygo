//go:build mygo_mfgpudiag

package main

import (
	"testing"
	"time"
)

func TestMFGPURealArguments(t *testing.T) {
	const receipt = "C:\\my results\\receipt.json"
	for _, args := range [][]string{nil, {home + "watch/sm1"}} {
		got, err := parseMFGPUReal(args)
		if err != nil || got != (mfGPURealOptions{}) {
			t.Fatalf("normal startup armed diagnostics: %+v, %v", got, err)
		}
	}
	for _, args := range [][]string{
		{mfGPURealFlag}, {mfGPURealFlag + "=gpu"}, {mfGPURealFlag, "gpu", "short", receipt, "sm1"},
		{mfGPURealFlag, "owner", "warm", receipt}, {mfGPURealFlag, "gpu", "21", receipt},
		{mfGPURealFlag, "gpu", "short", "relative.json"},
		{mfGPURealFlag, "gpu", "short", "\\\\server\\share\\out.json"},
		{mfGPURealFlag, "gpu", "short", "C:\\temp\\..\\out.json"},
		{mfGPURealFlag, "gpu", "short", "C:\\temp\\target.json:part.json"},
		{mfGPURealFlag, "gpu", "short", "C:\\temp\\out.zip"},
	} {
		if _, err := parseMFGPUReal(args); err == nil {
			t.Errorf("accepted %q", args)
		}
	}
	for _, mode := range []string{"baseline", "gpu"} {
		got, err := parseMFGPUReal([]string{mfGPURealFlag, mode, "warm", receipt})
		from, to := got.interval()
		if err != nil || got.mode != mode || got.receipt != receipt || from != 2*time.Minute || to != 12*time.Minute {
			t.Fatalf("valid arguments: %+v %v %v %v", got, from, to, err)
		}
	}
}

func TestMFGPURealLifecycle(t *testing.T) {
	from, to := (mfGPURealOptions{phase: "short"}).interval()
	p := mfGPURealProgress{from: from, to: to}
	if p.open(true) || p.attempt(true) || !p.request() || p.request() || p.attempt(false) ||
		!p.attempt(true) || p.attempt(true) || p.open(false) || !p.open(true) || p.open(true) {
		t.Fatal("comparison must admit exactly one ordinary playback request and matching signed-in backend open")
	}
	if mfGPURealRaster(640, 480) || mfGPURealRaster(1920, 1079) || !mfGPURealRaster(1920, 1080) {
		t.Fatal("requested High cannot stand in for the observed 1080p frame")
	}
	clock := func(at time.Duration, match, wantStart, wantEnd bool, wantReason string) {
		t.Helper()
		start, end, reason := p.clock(at, match)
		if start != wantStart || end != wantEnd || reason != wantReason {
			t.Fatalf("at %s got %v %v %q, want %v %v %q", at, start, end, reason, wantStart, wantEnd, wantReason)
		}
	}
	clock(from-time.Second, false, false, false, "")
	clock(from, false, false, false, "warm-start-unverified")
	clock(from+20*time.Millisecond, true, true, false, "")
	clock(from+20*time.Millisecond, true, false, false, "")
	clock(from, true, false, false, "clock-rewound")
	clock(to-10*time.Millisecond, true, false, false, "")
	clock(to+20*time.Millisecond, true, false, true, "")
}

func TestMFGPURealRejectsMissedBounds(t *testing.T) {
	p := mfGPURealProgress{from: 2 * time.Minute, to: 12 * time.Minute}
	if start, _, why := p.clock(p.from+2*time.Second, true); start || why != "warm-start-unverified" {
		t.Fatalf("late start %v %q", start, why)
	}
	if _, end, why := (&mfGPURealProgress{measuring: true, to: p.to}).clock(p.to+2*time.Second, true); end || why != "warm-end-unverified" {
		t.Fatalf("late end %v %q", end, why)
	}
}
