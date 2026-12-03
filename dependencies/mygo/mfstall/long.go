//go:build mygo_mf_stall_observer

package mfstall

import "time"

// The observer starts at detail Play. The 16-minute watchdog fits below
// 1024 one-second slots even if media time advances more slowly than wall time.
const activitySeconds = 1024

type DanmakuCounts struct {
	Passes           int `json:"passes"`
	CuesExamined     int `json:"cues_examined"`
	CuesActivated    int `json:"cues_activated"`
	Labels           int `json:"scene_labels"`
	Rebuilds         int `json:"lane_rebuilds"`
	BatchesInstalled int `json:"comment_batches_installed"`
	RowsInstalled    int `json:"comment_rows_installed"`
}

func (c *DanmakuCounts) add(d DanmakuCounts) {
	c.Passes += d.Passes
	c.CuesExamined += d.CuesExamined
	c.CuesActivated += d.CuesActivated
	c.Labels += d.Labels
	c.Rebuilds += d.Rebuilds
	c.BatchesInstalled += d.BatchesInstalled
	c.RowsInstalled += d.RowsInstalled
}

type DanmakuWindow struct {
	FromSecond int           `json:"from_wall_second"`
	ToSecond   int           `json:"to_wall_second_exclusive"`
	Counts     DanmakuCounts `json:"counts"`
}

type NearDanmaku struct {
	Start DanmakuWindow `json:"near_gap_start"`
	End   DanmakuWindow `json:"near_gap_end"`
}

func DanmakuPass(examined, activated, labels int, rebuild bool) {
	d := DanmakuCounts{Passes: 1, CuesExamined: examined, CuesActivated: activated, Labels: labels}
	if rebuild {
		d.Rebuilds = 1
	}
	noteDanmaku(d)
}

func CommentsInstalled(rows int) {
	noteDanmaku(DanmakuCounts{BatchesInstalled: 1, RowsInstalled: rows})
}

func noteDanmaku(d DanmakuCounts) {
	r := current.Load()
	if r == nil || !r.guest && r.flight == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.stopped || r.phase == guestEnded {
		return
	}
	at := r.now()
	if r.guest {
		r.meters[r.phase].addActivity(at, d)
	}
	if f := r.activeFlight(); f != nil {
		r.addFlight(f, flightRow{stage: flightCounts, start: at, end: at, counts: d}, 0)
	}
}

func (m *phaseMeter) addActivity(at int64, d DanmakuCounts) {
	sec := at / int64(time.Second)
	if at < 0 || sec >= activitySeconds {
		m.activityOmitted++
		return
	}
	m.activity[sec].add(d)
}

func (m *phaseMeter) activityWindow(from, to int) DanmakuWindow {
	from = max(0, min(from, activitySeconds))
	to = max(from, min(to, activitySeconds))
	w := DanmakuWindow{FromSecond: from, ToSecond: to}
	if m.activity != nil {
		for _, s := range m.activity[from:to] {
			w.Counts.add(s)
		}
	}
	return w
}

func (m *phaseMeter) activityReport() []DanmakuWindow {
	if m.activity == nil {
		return nil
	}
	var out []DanmakuWindow
	for sec := 0; sec < activitySeconds; sec += 60 {
		w := m.activityWindow(sec, sec+60)
		if w.Counts != (DanmakuCounts{}) {
			out = append(out, w)
		}
	}
	return out
}

func (m *phaseMeter) nearDanmaku(from, to int64) *NearDanmaku {
	if m.activity == nil || m.activityOmitted != 0 || to/int64(time.Second) >= activitySeconds {
		return nil
	}
	a, b := int(from/int64(time.Second)), int(to/int64(time.Second))
	return &NearDanmaku{m.activityWindow(a-1, a+1), m.activityWindow(b, b+2)}
}

type BufferInterval struct {
	PossibleFromNS int64 `json:"possible_from_ns"`
	FirstSeenNS    int64 `json:"first_seen_ns"`
	LastSeenNS     int64 `json:"last_seen_ns"`
	ToNS           int64 `json:"possible_to_ns"`
	Boundary       bool  `json:"ends_at_phase_or_report_boundary"`
}

type BufferReport struct {
	ClockViews    int              `json:"views_with_buffer_state"`
	BufferedViews int              `json:"buffered_views"`
	Intervals     []BufferInterval `json:"intervals"`
	Omitted       int              `json:"omitted_intervals"`
	ObservedNS    int64            `json:"observed_span_ns"`
	PossibleNS    int64            `json:"possible_span_ns"`
}

func (m *phaseMeter) observeBuffer(at int64, buffering bool) {
	m.bufferViews++
	if !buffering {
		m.finishBuffer(at, false)
		m.lastNonBuffer = at
		return
	}
	m.bufferedViews++
	if m.buffer.FirstSeenNS == 0 {
		from := m.lastNonBuffer
		if from == 0 {
			from = at
		}
		m.buffer = BufferInterval{PossibleFromNS: from, FirstSeenNS: at}
	}
	m.buffer.LastSeenNS = at
}

func (m *phaseMeter) finishBuffer(at int64, boundary bool) {
	if m.buffer.FirstSeenNS == 0 {
		return
	}
	s := m.buffer
	s.ToNS, s.Boundary = max(s.LastSeenNS, at), boundary
	m.buffer = BufferInterval{}
	m.observedBufferNS += max(0, s.LastSeenNS-s.FirstSeenNS)
	m.possibleBufferNS += max(0, s.ToNS-s.PossibleFromNS)
	if m.bufferKept < len(m.buffers) {
		m.buffers[m.bufferKept] = s
		m.bufferKept++
	} else {
		m.bufferOmitted++
	}
}

func (m *phaseMeter) bufferReport() BufferReport {
	return BufferReport{ClockViews: m.bufferViews, BufferedViews: m.bufferedViews,
		Intervals: append([]BufferInterval{}, m.buffers[:m.bufferKept]...), Omitted: m.bufferOmitted,
		ObservedNS: m.observedBufferNS, PossibleNS: m.possibleBufferNS}
}

type FrameClockStats struct {
	Fresh    int       `json:"fresh_steady_ticks"`
	Compared int       `json:"fresh_ticks_with_nearby_confirmed_clock"`
	Unknown  int       `json:"ticks_without_comparable_clock_or_pts"`
	Behind   Histogram `json:"candidate_pts_behind_app_clock"`
	Ahead    Histogram `json:"candidate_pts_ahead_of_app_clock"`
}

// FrameCandidate compares only a fresh tick with an app clock copied by the
// view shortly before that call. These are media time coordinates, not an
// estimate of when the frame reached the screen or of the audible clock.
func (s Span) FrameCandidate(engine uint64, pts100ns int64) {
	r := s.r
	if r == nil || !r.guest {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.stopped || r.engine != engine || r.phase != s.phase {
		return
	}
	r.meters[s.phase].frameCandidate(s.start, pts100ns)
}

func (m *phaseMeter) frameCandidate(start int64, pts100ns int64) {
	m.frames.Fresh++
	clock := m.lastClock
	const maxClockAge = int64(50 * time.Millisecond)
	if pts100ns < 0 || pts100ns > int64((24*time.Hour)/(100*time.Nanosecond)) ||
		clock.AtNS == 0 || clock.AtNS > start || start-clock.AtNS > maxClockAge || m.buffer.FirstSeenNS != 0 {
		m.frames.Unknown++
		return
	}
	m.frames.Compared++
	delta := clock.PositionMS - pts100ns/10000
	if delta >= 0 {
		m.frames.Behind.add(delta * int64(time.Millisecond))
	} else {
		m.frames.Ahead.add(-delta * int64(time.Millisecond))
	}
}
