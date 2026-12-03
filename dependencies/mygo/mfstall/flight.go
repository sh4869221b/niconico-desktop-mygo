//go:build mygo_mf_stall_observer

package mfstall

import (
	"cmp"
	"math/bits"
	"slices"
	"time"
)

const (
	flightRows       = 1024
	flightLongest    = 2
	flightWindows    = flightLongest + 2
	flightMargin     = int64(250 * time.Millisecond)
	flightShortLimit = int64(150 * time.Millisecond)
	flightMidLimit   = int64(250 * time.Millisecond)
	flightWriter     = stageCount
	flightClock      = stageCount + 1
	flightCounts     = stageCount + 2
)

type FlightReport struct {
	Windows            []FlightWindow `json:"windows"`
	Triggers           int            `json:"present_gap_triggers"`
	TriggersByDuration [3]int         `json:"triggers_100_lt150_150_lt250_ge250_ms"`
	Omitted            int            `json:"omitted_windows"`
	ReplacedLongest    int            `json:"replaced_longest_windows"`
	PendingLoss        int            `json:"untracked_span_starts"`
	MaxBookkeepNS      int64          `json:"max_record_bookkeeping_ns"`
}

type FlightWindow struct {
	Selection string        `json:"selection"`
	GapFromNS int64         `json:"gap_from_ns"`
	GapToNS   int64         `json:"gap_to_ns"`
	FromNS    int64         `json:"context_from_ns"`
	ToNS      int64         `json:"context_to_ns"`
	Complete  bool          `json:"complete"`
	Problems  []string      `json:"problems,omitempty"`
	Signature string        `json:"signature"`
	Rows      []FlightEvent `json:"events"`
}

type FlightEvent struct {
	Stage     string         `json:"stage"`
	ReceiptNS int64          `json:"recorded_ns"`
	StartNS   int64          `json:"start_ns"`
	EndNS     int64          `json:"end_ns"`
	Resource  uint64         `json:"resource,omitempty"`
	Result    uint32         `json:"result"`
	Writer    *WriterEvent   `json:"writer,omitempty"`
	Clock     *FlightClock   `json:"app_clock,omitempty"`
	Danmaku   *DanmakuCounts `json:"danmaku,omitempty"`
}

type FlightClock struct {
	PositionMS int64 `json:"position_ms"`
	Confirmed  bool  `json:"confirmed"`
	Buffering  bool  `json:"buffering"`
}

type flightRow struct {
	at, start, end int64
	resource       uint64
	result         uint32
	stage          Stage
	writer         WriterEvent
	clock          FlightClock
	counts         DanmakuCounts
}

type flightWindow struct {
	from, to, gapFrom, gapTo int64
	rows                     [flightRows]flightRow
	selection                string
	kept                     int
	final, before, after     bool
	pending                  bool
}

// All storage is fixed at opt-in. The recorder lock serializes insertions.
// Stage start and end retain their original monotonic times. Receipt time
// orders the ring across the UI and renderer threads.
type flightRecorder struct {
	opened, evictedAt  int64
	recent             [flightRows]flightRow
	next, count        int
	windows            [flightWindows]flightWindow
	triggers, loss     int
	triggersByDuration [3]int
	replacedLongest    int
	maxBookkeep        int64
	pending            uint32
	starts             [32]int64
	readerKeys         [keptResources]ReaderKeyObservation
}

func (r *Recorder) addFlight(f *flightRecorder, row flightRow, previousPresent int64) {
	at := r.now()
	f.add(at, row, previousPresent)
	f.maxBookkeep = max(f.maxBookkeep, r.now()-at)
}

func (r *Recorder) noteFlightClock(at int64, position time.Duration, confirmed, buffering bool) {
	if f := r.activeFlight(); f != nil {
		sample := FlightClock{Confirmed: confirmed, Buffering: buffering}
		if confirmed {
			sample.PositionMS = position.Milliseconds()
		}
		r.addFlight(f, flightRow{stage: flightClock, start: at, end: at, clock: sample}, 0)
	}
}

func (r *Recorder) activeFlight() *flightRecorder {
	if r.flight != nil && r.flight.opened != 0 && (!r.guest || r.phase == guestWarm) {
		return r.flight
	}
	return nil
}

func (f *flightRecorder) begin(at int64) int {
	if f == nil {
		return 0
	}
	slot := bits.TrailingZeros32(^f.pending)
	if slot == len(f.starts) {
		f.loss++
		return 0
	}
	f.pending |= 1 << slot
	f.starts[slot] = at
	return slot + 1
}

func (f *flightRecorder) release(token int) {
	if token != 0 {
		f.pending &^= 1 << (token - 1)
	}
}

func (f *flightRecorder) add(at int64, row flightRow, previousPresent int64) {
	row.at = at
	if f.count == len(f.recent) {
		f.evictedAt = f.recent[f.next].at
	} else {
		f.count++
	}
	f.recent[f.next] = row
	f.next = (f.next + 1) % len(f.recent)
	if previousPresent != 0 {
		f.selectWindow(previousPresent, row.end)
	}
	for i := range f.windows {
		w := &f.windows[i]
		if w.selection != "" && !w.final && at > w.to {
			f.freeze(w, true)
		}
	}
}

// Two slots preserve the longest gaps. Two others preserve the first gap
// with available history in each shorter duration band. A gap occupies one
// slot at most. Thresholds are fixed before recording, independent of cause.
func (f *flightRecorder) selectWindow(from, to int64) {
	f.triggers++
	length := to - from
	band := 2
	var reserve string
	switch {
	case length < flightShortLimit:
		band, reserve = 0, "first-100-to-under-150ms"
	case length < flightMidLimit:
		band, reserve = 1, "first-150-to-under-250ms"
	}
	f.triggersByDuration[band]++
	if reserve != "" {
		w := &f.windows[flightLongest+band]
		if w.selection == "" && f.hasHistory(from-flightMargin) {
			w.start(from, to, reserve)
			return
		}
	}

	weakest := &f.windows[0]
	for i := range flightLongest {
		w := &f.windows[i]
		if w.selection == "" {
			w.start(from, to, "longest")
			return
		}
		if w.duration() < weakest.duration() || w.duration() == weakest.duration() && w.gapTo > weakest.gapTo {
			weakest = w
		}
	}
	// An equal-duration later gap cannot displace an earlier one.
	if length > weakest.duration() {
		weakest.start(from, to, "longest")
		f.replacedLongest++
	}
}

func (f *flightRecorder) hasHistory(from int64) bool {
	return f.opened <= from && f.evictedAt < from
}

func (w *flightWindow) duration() int64 { return w.gapTo - w.gapFrom }

func (w *flightWindow) start(from, to int64, selection string) {
	w.from, w.to, w.gapFrom, w.gapTo = from-flightMargin, to+flightMargin, from, to
	w.selection = selection
	w.kept = 0
	w.final, w.before, w.after, w.pending = false, false, false, false
}

func (f *flightRecorder) freeze(w *flightWindow, after bool) {
	w.final, w.after = true, after
	w.before = f.hasHistory(w.from)
	for pending := f.pending; pending != 0; pending &= pending - 1 {
		w.pending = w.pending || f.starts[bits.TrailingZeros32(pending)] < w.gapTo
	}
	for i := range f.count {
		row := f.recent[(len(f.recent)+f.next-f.count+i)%len(f.recent)]
		if row.at >= w.from && row.at <= w.to {
			w.rows[w.kept] = row
			w.kept++
		}
	}
}

func (f *flightRecorder) report(invalid bool) *FlightReport {
	if f == nil {
		return nil
	}
	out := &FlightReport{Windows: []FlightWindow{}, Triggers: f.triggers, TriggersByDuration: f.triggersByDuration,
		ReplacedLongest: f.replacedLongest, PendingLoss: f.loss, MaxBookkeepNS: f.maxBookkeep}
	for i := range f.windows {
		w := &f.windows[i]
		if w.selection == "" {
			continue
		}
		if !w.final {
			f.freeze(w, false)
		}
		out.Windows = append(out.Windows, w.report(invalid || f.loss != 0))
	}
	out.Omitted = f.triggers - len(out.Windows)
	slices.SortFunc(out.Windows, func(a, b FlightWindow) int {
		if order := cmp.Compare(b.GapToNS-b.GapFromNS, a.GapToNS-a.GapFromNS); order != 0 {
			return order
		}
		return cmp.Compare(a.GapToNS, b.GapToNS)
	})
	return out
}

func (w *flightWindow) report(invalid bool) FlightWindow {
	out := FlightWindow{Selection: w.selection, GapFromNS: w.gapFrom, GapToNS: w.gapTo, FromNS: w.from, ToNS: w.to, Signature: "unknown",
		Rows: make([]FlightEvent, 0, w.kept)}
	for i := range w.rows[:w.kept] {
		out.Rows = append(out.Rows, w.rows[i].event())
	}
	if invalid {
		out.Problems = append(out.Problems, "scope-order-or-observer-loss")
	}
	if !w.before {
		out.Problems = append(out.Problems, "pre-context-unavailable")
	}
	if !w.after {
		out.Problems = append(out.Problems, "post-context-unavailable")
	}
	if w.pending {
		out.Problems = append(out.Problems, "stage-still-in-flight")
	}
	out.Complete = len(out.Problems) == 0
	if out.Complete {
		out.Signature = w.signature()
	}
	return out
}

func (row *flightRow) event() FlightEvent {
	out := FlightEvent{ReceiptNS: row.at, StartNS: row.start, EndNS: row.end, Resource: row.resource, Result: row.result}
	switch row.stage {
	case flightWriter:
		out.Stage, out.Writer = "mf-writer", new(row.writer)
	case flightClock:
		out.Stage, out.Clock = "playback-sample", new(row.clock)
	case flightCounts:
		out.Stage, out.Danmaku = "danmaku-counts", new(row.counts)
	default:
		out.Stage = stageNames[row.stage]
	}
	return out
}

// Signature identifies a unique measured interval, not a cause. Failed
// calls, observed buffering, and unfinished/missing evidence cannot establish
// a natural signature. The fixture injection has an explicit marker.
func (w *flightWindow) signature() string {
	const required = 1<<Tick | 1<<flightWriter | 1<<View | 1<<Overlay | 1<<Present | 1<<flightClock
	var before, after uint32
	var buffered, failed, crossesGap bool
	var candidate string
	var candidateFrom, candidateTo, injectionFrom, injectionTo int64
	var matches, injected int
	count := func(name string, start, end int64) {
		if min(end, w.gapTo)-max(start, w.gapFrom) < int64(longInterval) {
			return
		}
		if start < w.gapFrom || end > w.gapTo {
			crossesGap = true
			return
		}
		candidate, candidateFrom, candidateTo = name, start, end
		matches++
	}
	for _, e := range w.rows[:w.kept] {
		intersects := e.start <= w.gapTo && e.end >= w.gapFrom
		if e.stage == Present && e.result != 0 {
			failed = failed || intersects
			continue
		}
		if e.stage == flightClock {
			buffered = buffered || e.clock.Buffering
			if !e.clock.Confirmed {
				continue
			}
		}
		if e.end <= w.gapFrom {
			before |= 1 << e.stage
		}
		if e.start >= w.gapTo {
			after |= 1 << e.stage
		}
		switch e.stage {
		case flightWriter:
			v := &e.writer
			failed = failed || intersects && (!v.Paired || v.TransferHR != 0)
			if !v.Paired || v.TransferHR != 0 {
				continue
			}
			if v.Injected && v.AtNS[TransferReturn] >= w.gapFrom && v.AtNS[ReleaseEnter] <= w.gapTo &&
				v.AtNS[ReleaseEnter]-v.AtNS[TransferReturn] >= int64(200*time.Millisecond) {
				injected++
				injectionFrom, injectionTo = v.StartNS, v.AtNS[ReleaseReturn]
			}
			start := v.StartNS
			for i, name := range [...]string{"writer-acquire", "writer-pre-transfer", "mf-transfer-call", "writer-post-transfer", "writer-release"} {
				count(name, start, v.AtNS[i])
				start = v.AtNS[i]
			}
		case Readback:
			// This is existing CPU fallback work, with no matching
			// GPU-only stage attribution inside an overlapping gap.
			failed = failed || intersects
		case Present, Tick, ReadKey, ReadRelease, DanmakuWork, CommentInstall:
			failed = failed || intersects && (e.result > 1 || (e.stage == ReadKey || e.stage == ReadRelease) && e.result != 0)
			count(stageNames[e.stage], e.start, e.end)
		}
	}
	if buffered || failed || before&required != required || after&required != required {
		return "unknown"
	}
	if injected == 1 && w.viewEncloses(injectionFrom, injectionTo) {
		return "injected-writer-post-transfer"
	}
	if matches == 1 && !crossesGap && (candidate == stageNames[Present] || candidate == stageNames[ReadKey] || candidate == stageNames[ReadRelease] || w.viewEncloses(candidateFrom, candidateTo)) {
		return candidate
	}
	return "unknown"
}

func (w *flightWindow) viewEncloses(from, to int64) bool {
	for _, row := range w.rows[:w.kept] {
		if row.stage == View && row.start <= from && row.end >= to {
			return true
		}
	}
	return false
}
