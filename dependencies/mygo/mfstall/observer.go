//go:build mygo_mf_stall_observer

package mfstall

import (
	"sync"
	"sync/atomic"
	"time"
)

const keptIntervals = 96
const longInterval = 100 * time.Millisecond

var current atomic.Pointer[Recorder]

func Active() bool { return current.Load() != nil }

type Recorder struct {
	origin                                           time.Time
	mu                                               sync.Mutex
	stopped                                          bool
	gap                                              [stageCount]int64
	stages                                           [stageCount]Counters
	writerCount, writerLong, writerUnknown, injected int
	lastWriterNS                                     int64
	writers                                          [keptIntervals]WriterEvent
	writerNotes, writerOmitted                       int
	spans                                            [keptIntervals]Event
	spanNotes, spanOmitted                           int
	recordMaxNS                                      int64
	fixtureHold                                      atomic.Bool
}

type Counters struct {
	FirstNS    int64 `json:"first_completion_ns"`
	LastNS     int64 `json:"last_completion_ns"`
	Calls      int   `json:"calls"`
	SOK        int   `json:"s_ok"`
	LongCalls  int   `json:"calls_at_least_100ms"`
	MaxNS      int64 `json:"max_ns"`
	LongGaps   int   `json:"completion_gaps_at_least_100ms"`
	MaxGapNS   int64 `json:"max_completion_gap_ns"`
	OutOfOrder int   `json:"out_of_order_completions"`
}

type Event struct {
	Stage                string `json:"stage"`
	Resource             uint64 `json:"resource,omitempty"`
	StartNS              int64  `json:"start_ns"`
	EndNS                int64  `json:"end_ns"`
	PreviousCompletionNS int64  `json:"prior_completion_ns,omitempty"`
	Result               uint32 `json:"result"`
}

type WriterEvent struct {
	Engine         uint64            `json:"engine"`
	Resource       uint64            `json:"resource"`
	SeekGeneration Generation        `json:"seek_request_generation"`
	StartNS        int64             `json:"acquire_enter_ns"`
	AtNS           [boundaries]int64 `json:"acquire_return_transfer_enter_transfer_return_release_enter_release_return_ns"`
	AcquiredHR     uint32            `json:"acquire_hresult"`
	TransferHR     uint32            `json:"transfer_hresult"`
	ReleaseHR      uint32            `json:"release_hresult"`
	Injected       bool              `json:"injected"`
	Paired         bool              `json:"paired"`
}

type Report struct {
	Stages             map[string]Counters `json:"stages"`
	WriterAttempts     int                 `json:"writer_attempts"`
	LongWriterHolds    int                 `json:"writer_holds_at_least_100ms"`
	UnknownWriterHolds int                 `json:"unknown_writer_holds"`
	Injected           int                 `json:"injected"`
	LastWriterNS       int64               `json:"last_writer_ns"`
	Writers            []WriterEvent       `json:"writer_intervals"`
	WriterOmitted      int                 `json:"omitted_writer_intervals"`
	Events             []Event             `json:"slow_stage_and_gap_intervals"`
	EventOmitted       int                 `json:"omitted_stage_intervals"`
	MaxRecordNS        int64               `json:"max_record_completion_cost_ns"`
}

var stageNames = [stageCount]string{"native-view", "overlay-scene", "mf-tick", "renderer-read-key", "dxgi-present",
	"first-presented", "startup-seek", "seek", "new-surface", "resize-observed", "close"}

func Start() *Recorder {
	r := &Recorder{origin: time.Now()}
	if !current.CompareAndSwap(nil, r) {
		return nil
	}
	return r
}

// Stop is called after App.Run or by a test after its outstanding calls drain.
func (r *Recorder) Stop() Report {
	current.CompareAndSwap(r, nil)
	r.mu.Lock()
	defer r.mu.Unlock()
	r.stopped = true
	out := Report{Stages: make(map[string]Counters, stageCount),
		WriterAttempts: r.writerCount, LongWriterHolds: r.writerLong, UnknownWriterHolds: r.writerUnknown,
		Injected: r.injected, LastWriterNS: r.lastWriterNS, WriterOmitted: r.writerOmitted, EventOmitted: r.spanOmitted,
		MaxRecordNS: r.recordMaxNS}
	for i, counts := range r.stages {
		out.Stages[stageNames[i]] = counts
	}
	out.Writers = append([]WriterEvent{}, r.writers[:r.writerNotes]...)
	out.Events = append([]Event{}, r.spans[:r.spanNotes]...)
	return out
}

// ArmSyntheticFixture is called only by the generated-media Windows test.
// The app never calls it, including when report output is enabled.
func (r *Recorder) ArmSyntheticFixture() {
	r.fixtureHold.Store(true)
}

func (r *Recorder) now() int64 { return time.Since(r.origin).Nanoseconds() }

type Span struct {
	r        *Recorder
	stage    Stage
	resource uint64
	start    int64
}

func Begin(stage Stage, resource uint64) Span {
	r := current.Load()
	if r == nil {
		return Span{}
	}
	return Span{r, stage, resource, r.now()}
}

func (s Span) End(hr uintptr) {
	if s.r == nil {
		return
	}
	s.r.record(s.stage, s.resource, s.start, s.r.now(), uint32(hr))
}

func (r *Recorder) record(stage Stage, resource uint64, start, end int64, hr uint32) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.stopped {
		return
	}
	c := &r.stages[stage]
	if c.Calls == 0 {
		c.FirstNS = end
	}
	c.LastNS = max(c.LastNS, end)
	c.Calls++
	if hr == 0 {
		c.SOK++
	}
	dt := end - start
	c.MaxNS = max(c.MaxNS, dt)
	if dt >= int64(longInterval) {
		c.LongCalls++
	}
	// Compare successful Present returns, and view/overlay completions only.
	// The enclosing run may include pause, occlusion or deliberate teardown.
	var previous int64
	if stage == View || stage == Overlay || stage == Present && hr == 0 {
		previous = r.gap[stage]
		if end < previous {
			c.OutOfOrder++
			previous = 0
		} else if previous != 0 {
			gap := end - previous
			c.MaxGapNS = max(c.MaxGapNS, gap)
			if gap >= int64(longInterval) {
				c.LongGaps++
			}
			if gap < int64(longInterval) {
				previous = 0
			}
		}
		r.gap[stage] = max(r.gap[stage], end)
	}
	if dt >= int64(longInterval) || previous != 0 {
		if r.spanNotes < len(r.spans) {
			r.spans[r.spanNotes] = Event{stageNames[stage], resource, start, end, previous, hr}
			r.spanNotes++
		} else {
			r.spanOmitted++
		}
	}
	r.recordMaxNS = max(r.recordMaxNS, r.now()-end)
}

type Writer struct {
	r     *Recorder
	event WriterEvent
	seen  uint8
}

// Generation follows existing MF seek requests on the UI thread.
// It is not proof that a decoded frame belongs to that request.
type Generation uint64

func (g *Generation) Bump() { *g = *g + 1 }

func BeginWriter(engine, resource uint64, generation Generation) Writer {
	r := current.Load()
	if r == nil {
		return Writer{}
	}
	return Writer{r: r, event: WriterEvent{Engine: engine, Resource: resource, SeekGeneration: generation, StartNS: r.now()}}
}

func (w *Writer) At(boundary int, hr uintptr) {
	if w.r == nil {
		return
	}
	w.event.AtNS[boundary] = w.r.now()
	w.seen |= 1 << boundary
	switch boundary {
	case Acquired:
		w.event.AcquiredHR = uint32(hr)
	case TransferReturn:
		w.event.TransferHR = uint32(hr)
	case ReleaseReturn:
		w.event.ReleaseHR = uint32(hr)
	}
}

func (w *Writer) FixtureHold() {
	if w.r == nil || !w.r.fixtureHold.CompareAndSwap(true, false) {
		return
	}
	w.event.Injected = true
	time.Sleep(200 * time.Millisecond)
}

func (w *Writer) End() {
	r := w.r
	if r == nil {
		return
	}
	event := w.event
	end := r.now()
	event.Paired = w.seen == (1<<boundaries)-1 && event.AcquiredHR == 0 && event.ReleaseHR == 0
	previous := event.StartNS
	for _, at := range event.AtNS {
		if at < previous {
			event.Paired = false
		}
		previous = at
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.stopped {
		return
	}
	r.writerCount++
	r.lastWriterNS = end
	if !event.Paired {
		r.writerUnknown++
	}
	hold := event.Paired && event.AtNS[ReleaseReturn]-event.AtNS[Acquired] >= int64(longInterval)
	if hold {
		r.writerLong++
	}
	if event.Injected {
		r.injected++
	}
	// Fast, ordinary transfers are represented by the totals. Retain
	// anomalous attempts and successful long holds for explicit joins.
	if hold || event.Injected || !event.Paired || event.TransferHR != 0 ||
		end-event.StartNS >= int64(longInterval) {
		if r.writerNotes < len(r.writers) {
			r.writers[r.writerNotes] = event
			r.writerNotes++
		} else {
			r.writerOmitted++
		}
	}
	r.recordMaxNS = max(r.recordMaxNS, r.now()-end)
}
