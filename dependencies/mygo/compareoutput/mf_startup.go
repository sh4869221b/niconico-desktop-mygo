package compareoutput

import (
	"math"
	"sync"
)

// MFStartup records bounded evidence for the initial 30 fps fixture attempt.
// Media Engine and UI observations are owned by the UI thread. Only the
// fixed-class loopback request counters can be updated by a server goroutine.
type MFStartup struct {
	OpenedAt int64                    `json:"opened_qpc"`
	EndedAt  int64                    `json:"ended_qpc,omitempty"`
	Outcome  string                   `json:"outcome"`
	ClockOK  bool                     `json:"qpc_valid"`
	Stages   map[string]*StartupStage `json:"stages"`
	Requests map[string]HTTPRequest   `json:"loopback_requests"`
	httpMu   sync.Mutex
}

type StartupStage struct {
	First    int64          `json:"first_qpc"`
	Total    int            `json:"count"`
	Values   map[uint32]int `json:"counts_by_value"`
	Overflow int            `json:"other_values,omitempty"`
}

type HTTPRequest struct {
	First int64 `json:"first_qpc"`
	Count int   `json:"get_count"`
}

func NewMFStartup() *MFStartup {
	return &MFStartup{ClockOK: true, Stages: make(map[string]*StartupStage), Requests: make(map[string]HTTPRequest)}
}

func (s *MFStartup) Open(now int64) {
	if s.OpenedAt != 0 || s.Outcome != "" {
		return
	}
	s.OpenedAt = now
	s.ClockOK = now > 0
}

func (s *MFStartup) Observe(stage string, value uint32, now func() int64) {
	if s.Outcome != "" {
		return
	}
	p := s.Stages[stage]
	if p == nil {
		p = &StartupStage{First: now(), Values: make(map[uint32]int)}
		s.ClockOK = s.ClockOK && p.First > 0 && p.First >= s.OpenedAt
		s.Stages[stage] = p
	}
	p.Total++
	if _, known := p.Values[value]; known || len(p.Values) < 16 {
		p.Values[value]++
	} else {
		p.Overflow++
	}
}

// Request records arrival, not the result or consumption of bytes by MF.
// The clock is read under the same lock as Finish, so counts stop at EndedAt.
func (s *MFStartup) Request(class string, now func() int64) {
	s.httpMu.Lock()
	defer s.httpMu.Unlock()
	if s.Outcome != "" {
		return
	}
	p := s.Requests[class]
	if p.Count == 0 {
		p.First = now()
	}
	p.Count++
	s.Requests[class] = p
}

// Identify only the fixed fixture files, without retaining raw requests.
func StartupRequestClass(path string) string {
	switch path {
	case "/master.m3u8":
		return "master"
	case "/high/index.m3u8":
		return "high-playlist"
	case "/high/seg000.ts":
		return "opening-segment"
	case "/high/seg001.ts", "/high/seg002.ts", "/high/seg003.ts", "/high/seg004.ts":
		return "remaining-pre-hold-segments"
	case "/high/seg005.ts":
		return "hold-segment"
	case "/high/seg006.ts", "/high/seg007.ts", "/high/seg008.ts", "/high/seg009.ts", "/high/seg010.ts", "/high/seg011.ts", "/high/seg012.ts", "/high/seg013.ts", "/high/seg014.ts":
		return "post-hold-segments"
	default:
		return "other-local-path"
	}
}

func (s *MFStartup) Finish(outcome string, now func() int64) {
	s.httpMu.Lock()
	defer s.httpMu.Unlock()
	if s.Outcome != "" {
		return
	}
	s.EndedAt = now()
	s.Outcome = outcome
	s.ClockOK = s.ClockOK && s.OpenedAt > 0 && s.EndedAt >= s.OpenedAt
	for _, p := range s.Requests {
		s.ClockOK = s.ClockOK && s.OpenedAt <= p.First && p.First <= s.EndedAt
	}
	for _, p := range s.Stages {
		s.ClockOK = s.ClockOK && p.First <= s.EndedAt
	}
}

// StartupReject mirrors the existing clock and PTS gates for diagnosis. The
// caller still uses its original acceptance check and transfer decisions.
func StartupReject(target, clock float64, pts int64) uint32 {
	var mask uint32
	const clockInvalid, clockBehind, clockAhead = 1, 2, 4
	const ptsNegative, ptsBehind, ptsAhead = 8, 16, 32
	delta := clock - target
	switch {
	case math.IsNaN(clock) || math.IsInf(clock, 0):
		mask |= clockInvalid
	case delta < -0.016:
		mask |= clockBehind
	case delta > 0.016:
		mask |= clockAhead
	}
	switch deltaPTS := float64(pts)/10_000_000 - target; {
	case pts < 0:
		mask |= ptsNegative
	case deltaPTS < -0.25:
		mask |= ptsBehind
	case deltaPTS > 0.10:
		mask |= ptsAhead
	}
	return mask
}
