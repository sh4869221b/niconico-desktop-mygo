package compareoutput

import (
	"math"
	"sync"
	"testing"
)

func TestMFStartupCaptureRejection(t *testing.T) {
	for _, tc := range []struct {
		name          string
		target, clock float64
		pts           int64
		want          uint32
	}{
		{"inclusive clock and PTS limits", 0, .016, 1_000_000, 0},
		{"exact early clock limit", 0, -.016, 0, 0},
		{"nonfinite clock and negative PTS", 0, math.NaN(), -1, 9},
		{"invalid infinite clock", 0, math.Inf(1), 0, 1},
		{"clock only", 0, .033, 0, 4},
		{"late PTS only", 0, 0, 1_000_001, 32},
		{"clock and PTS early", 2, 1.8, 16_000_000, 18},
		{"early PTS at limit", 2, 2, 17_500_000, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := StartupReject(tc.target, tc.clock, tc.pts)
			if got != tc.want {
				t.Fatalf("mask %d, want %d", got, tc.want)
			}
		})
	}
}

func TestMFStartupFreezesFirstAttempt(t *testing.T) {
	s := NewMFStartup()
	s.Open(100)
	reads := 0
	now := func() int64 { reads++; return 100 + int64(reads) }
	for n := uint32(0); n < 100; n++ {
		s.Observe("tick", n, now)
	}
	s.Request(StartupRequestClass("/high/seg005.ts"), now)
	s.Finish("frame-deadline", now)
	s.Open(200)
	s.Observe("tick", 0, now)
	s.Request(StartupRequestClass("/high/seg005.ts"), now)
	s.Finish("ui-start-presented", now)
	stage := s.Stages["tick"]
	if reads != 3 || !s.ClockOK || s.Outcome != "frame-deadline" || s.OpenedAt != 100 || s.EndedAt != 103 ||
		stage.Total != 100 || stage.First != 101 || len(stage.Values) != 16 || stage.Overflow != 84 ||
		s.Requests["hold-segment"] != (HTTPRequest{First: 102, Count: 1}) {
		t.Fatalf("unexpected startup evidence: %+v, tick %+v", s, stage)
	}
}

func TestMFStartupHTTPArrivalsCutOffAtOutcome(t *testing.T) {
	s := NewMFStartup()
	s.Open(100)
	now := func() int64 { return 101 }
	var requests sync.WaitGroup
	for range 8 {
		requests.Go(func() { s.Request(StartupRequestClass("/high/seg000.ts"), now) })
	}
	s.Finish("ui-start-presented", now)
	requests.Wait()
	got := s.Requests["opening-segment"]
	if !s.ClockOK || got.Count > 8 || (got.Count > 0 && got.First != s.EndedAt) {
		t.Fatalf("wrong cutoff: %+v", s)
	}
	s.Request(StartupRequestClass("/high/seg001.ts"), now)
	if _, recorded := s.Requests["remaining-pre-hold-segments"]; recorded {
		t.Fatal("recorded a post-outcome request")
	}
	if StartupRequestClass("/not-a-fixture-path") != "other-local-path" {
		t.Fatal("unexpected input must be represented by its class only")
	}
}

func TestMFStartupInvalidClockIsVisible(t *testing.T) {
	s := NewMFStartup()
	s.Open(100)
	s.Request("high-playlist", func() int64 { return 0 })
	s.Finish("frame-deadline", func() int64 { return 110 })
	if s.ClockOK {
		t.Fatal("clock evidence considered valid")
	}
}
