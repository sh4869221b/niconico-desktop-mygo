package main

import (
	"testing"
	"time"
)

const (
	wakeControlDelay58       = 20 * time.Second
	wakeObserveFor58         = 24 * time.Second
	wakeRetryEvery58         = time.Second
	wakeTargetTolerance100ns = int64(2 * time.Second / (100 * time.Nanosecond))
)

// The engine and issued request identify the application's current Seek.
// Media Foundation does not identify an individual picture's seek request;
// require a successful transfer near this target as well.
type pausedSeekWake58 struct {
	engine, issued uint64
	target         int64
	until          time.Time
	eligible       bool
	complete       bool
}

func (p *pausedSeekWake58) observe(engine, issued uint64, decision string, transferred bool, pts int64) {
	if p.engine != engine || p.issued != issued {
		return
	}
	if target := p.target / 100; transferred && pts >= 0 && pts >= target-wakeTargetTolerance100ns && pts <= target+wakeTargetTolerance100ns {
		p.complete = true
	}
	// The existing frame loop consumed landing without entering FrameStep.
	// Leave all other landing and FrameStep paths to the unmodified player.
	if decision == "no_sentinel" {
		p.eligible = true
	}
}

func (p *pausedSeekWake58) canRequest(current *pausedSeekWake58, paused bool, now time.Time) bool {
	return current == p && paused && p.eligible && !p.complete && !now.After(p.until)
}

func TestMeasure58PausedWakeRequiresCurrentLandedSeekAndStops(t *testing.T) {
	now := time.Unix(1, 0)
	p := &pausedSeekWake58{engine: 7, issued: 2, target: int64(566 * time.Second), until: now.Add(wakeControlDelay58)}
	p.observe(8, 2, "no_sentinel", false, 0)
	p.observe(7, 1, "no_sentinel", false, 0)
	p.observe(7, 2, "step_called", false, 0)
	if p.canRequest(p, true, now) {
		t.Fatal("armed before the current no-sentinel landing")
	}
	p.observe(7, 2, "no_sentinel", false, 0)
	p.observe(7, 2, "not_landed", true, int64(5*time.Second)/100)
	p.observe(7, 1, "not_landed", true, p.target/100)
	p.observe(7, 2, "not_landed", false, p.target/100)
	if !p.canRequest(p, true, now) {
		t.Fatal("wrong picture or unsuccessful transfer completed the probe")
	}
	if p.canRequest(p, false, now) || p.canRequest(nil, true, now) ||
		p.canRequest(&pausedSeekWake58{issued: 3}, true, now) || p.canRequest(p, true, p.until.Add(time.Nanosecond)) {
		t.Fatal("redraw survived Play, close, a newer Seek, or the deadline")
	}
	p.observe(7, 2, "not_landed", true, p.target/100)
	if p.canRequest(p, true, now) {
		t.Fatal("target picture left a redraw pending")
	}
}
