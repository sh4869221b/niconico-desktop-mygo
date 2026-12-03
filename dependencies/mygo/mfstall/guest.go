//go:build mygo_mf_stall_observer

package mfstall

import "time"

const (
	guestStartup = iota
	guestLeadIn
	guestWarm
	guestEnded
)

const WarmStart = 2 * time.Minute
const WarmEnd = 12 * time.Minute

type Histogram struct {
	Bins  [4]int `json:"lt16_lt50_lt100_ge100_ms"`
	MaxNS int64  `json:"max_ns"`
}

func (h *Histogram) add(ns int64) {
	index := 0
	switch {
	case ns >= int64(100*time.Millisecond):
		index = 3
	case ns >= int64(50*time.Millisecond):
		index = 2
	case ns >= int64(16*time.Millisecond):
		index = 1
	}
	h.Bins[index]++
	h.MaxNS = max(h.MaxNS, ns)
}

type ClockSample struct {
	AtNS       int64 `json:"at_ns"`
	PositionMS int64 `json:"position_ms"`
}

type ClockInterval struct {
	Before ClockSample `json:"before"`
	After  ClockSample `json:"after"`
}

type ClockStats struct {
	Confirmed int `json:"confirmed_samples"`
	Missing   int `json:"unconfirmed_samples"`
	Advances  int `json:"advances"`
	Repeats   int `json:"repeats"`
	Rewinds   int `json:"rewinds"`
}

type PhaseReport struct {
	Report
	Clock           ClockStats      `json:"app_clock"`
	ClockIntervals  []ClockInterval `json:"app_clock_intervals_at_least_100ms"`
	ClockOmitted    int             `json:"omitted_clock_intervals"`
	Buffer          BufferReport    `json:"buffering"`
	Frames          FrameClockStats `json:"fresh_frame_clock"`
	Activity        []DanmakuWindow `json:"danmaku_by_wall_minute"`
	ActivityOmitted int             `json:"omitted_danmaku_samples"`
}

type GuestReport struct {
	Startup            PhaseReport  `json:"startup"`
	LeadIn             PhaseReport  `json:"lead_in"`
	Warm               PhaseReport  `json:"warm_120_to_720"`
	WarmEntry          *ClockSample `json:"warm_entry,omitempty"`
	WarmExit           *ClockSample `json:"warm_exit,omitempty"`
	RendererIdentified bool         `json:"renderer_identified"`
	ScopeIncomplete    bool         `json:"scope_incomplete"`
}

func (m *phaseMeter) phaseReport() PhaseReport {
	return PhaseReport{Report: m.report(), Clock: m.clock, ClockIntervals: append([]ClockInterval{}, m.clockNotes[:m.clockKept]...),
		ClockOmitted: m.clockOmitted, Buffer: m.bufferReport(), Frames: m.frames,
		Activity: m.activityReport(), ActivityOmitted: m.activityOmitted}
}

func (r *Recorder) warmReport() PhaseReport {
	out := r.meters[guestWarm].phaseReport()
	out.Flight = r.flight.report(r.scopeIncomplete || out.Stages["dxgi-present"].OutOfOrder != 0)
	return out
}

func (r *Recorder) FinishGuest() GuestReport {
	current.CompareAndSwap(r, nil)
	r.mu.Lock()
	defer r.mu.Unlock()
	r.stopped = true
	if r.phase != guestEnded {
		r.meters[r.phase].finishBuffer(r.now(), true)
	}
	return GuestReport{Startup: r.meters[guestStartup].phaseReport(), LeadIn: r.meters[guestLeadIn].phaseReport(),
		Warm: r.warmReport(), WarmEntry: r.warmEntry, WarmExit: r.warmExit,
		RendererIdentified: r.renderer != 0, ScopeIncomplete: r.scopeIncomplete}
}

// ObserveClock consumes the view's existing measurement. Phase boundaries
// are sampled at the first confirmed view at or past their media position.
func (r *Recorder) ObserveClock(position time.Duration, confirmed bool) {
	r.ObservePlayback(position, confirmed, false)
}

func (r *Recorder) ObservePlayback(position time.Duration, confirmed bool, buffering bool) {
	r.observePlaybackAt(r.now(), position, confirmed, buffering)
}

func (r *Recorder) observePlaybackAt(at int64, position time.Duration, confirmed bool, buffering bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.guest || r.stopped || r.phase == guestEnded {
		return
	}
	if confirmed {
		s := ClockSample{at, position.Milliseconds()}
		if r.phase == guestLeadIn && position >= WarmStart && position < WarmEnd {
			r.meters[r.phase].finishBuffer(at, true)
			r.phase = guestWarm
			r.warmEntry = new(s)
			if r.flight != nil {
				r.flight.opened = at
			}
		}
		if position >= WarmEnd {
			if r.phase == guestWarm {
				r.warmExit = new(s)
			}
			r.meters[r.phase].finishBuffer(at, true)
			r.phase = guestEnded
			return
		}
		m := &r.meters[r.phase]
		m.observeBuffer(at, buffering)
		r.noteFlightClock(at, position, confirmed, buffering)
		m.clock.Confirmed++
		if previous := m.lastClock; previous.AtNS > 0 {
			switch {
			case s.PositionMS > previous.PositionMS:
				m.clock.Advances++
			case s.PositionMS < previous.PositionMS:
				m.clock.Rewinds++
			default:
				m.clock.Repeats++
			}
			if s.AtNS-previous.AtNS >= int64(longInterval) {
				if m.clockKept < len(m.clockNotes) {
					m.clockNotes[m.clockKept] = ClockInterval{previous, s}
					m.clockKept++
				} else {
					m.clockOmitted++
				}
			}
		}
		m.lastClock = s
	} else {
		m := &r.meters[r.phase]
		m.observeBuffer(at, buffering)
		r.noteFlightClock(at, position, confirmed, buffering)
		m.clock.Missing++
		m.lastClock = ClockSample{}
	}
}

func FirstPicture(engine uint64) {
	Begin(FirstPresented, engine).End(0)
	r := current.Load()
	if r == nil || !r.guest {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.stopped && r.engine == engine && r.phase == guestStartup {
		r.meters[r.phase].finishBuffer(r.now(), true)
		r.phase = guestLeadIn
	}
}

func NewVideoSurface(engine, resource uint64) {
	r := current.Load()
	if r == nil {
		return
	}
	if r.guest {
		r.mu.Lock()
		if r.engine == 0 {
			r.engine = engine
		}
		if resource == 0 || r.engine != engine || r.resourceCount == len(r.targetResources) {
			r.scopeIncomplete = true
			r.mu.Unlock()
			return
		}
		r.targetResources[r.resourceCount] = resource
		r.resourceCount++
		r.mu.Unlock()
	}
	Begin(NewSurface, resource).End(0)
}

// targetResource requires r.mu. NativeIDs are local monotonic texture IDs,
// rather than handle values; the registry only holds IDs for the guest engine.
func (r *Recorder) targetResource(resource uint64) bool {
	for _, target := range r.targetResources[:r.resourceCount] {
		if target == resource {
			return true
		}
	}
	return false
}

func BeginReader(renderer uintptr, resource uint64) Span {
	return beginRendererKey(ReadKey, renderer, resource)
}

// RendererKey carries the ordinal from a renderer's acquire to its
// matching release. An ordinary build only retains the mutex value.
type RendererKey struct {
	mutex    uintptr
	resource uint64
}

func TrackRendererKey(mutex uintptr, resource uint64) RendererKey {
	return RendererKey{mutex: mutex, resource: resource}
}

func RendererMutex(key RendererKey) uintptr { return key.mutex }

func BeginReaderRelease(renderer uintptr, key RendererKey) Span {
	return beginRendererKey(ReadRelease, renderer, key.resource)
}

func beginRendererKey(stage Stage, renderer uintptr, resource uint64) Span {
	r := current.Load()
	if r == nil || stage == ReadRelease && r.flight == nil {
		return Span{}
	}
	if r.guest {
		r.mu.Lock()
		if !r.targetResource(resource) {
			r.mu.Unlock()
			return Span{}
		}
		if renderer == 0 || r.renderer != 0 && r.renderer != renderer {
			r.scopeIncomplete = true
			r.mu.Unlock()
			return Span{}
		}
		r.renderer = renderer
		r.mu.Unlock()
	}
	return begin(r, stage, resource, 0)
}

func BeginPresent(renderer uintptr) Span { return begin(current.Load(), Present, 0, renderer) }
