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

const keptResources = 32

type Recorder struct {
	origin              time.Time
	mu                  sync.Mutex
	stopped             bool
	guest               bool
	phase               int
	engine              uint64
	renderer            uintptr // in-memory equality only
	targetResources     [keptResources]uint64
	resourceCount       int
	scopeIncomplete     bool
	meters              [3]phaseMeter
	warmEntry, warmExit *ClockSample
	fixtureHold         fixtureFlag
	flight              *flightRecorder
}

type phaseMeter struct {
	gap                                                   [stageCount]int64
	stages                                                [stageCount]Counters
	writerCount, writerLong, writerUnknown, injected      int
	lastWriterNS                                          int64
	writers                                               [keptIntervals]WriterEvent
	writerNotes, writerOmitted                            int
	spans                                                 [keptIntervals]Event
	spanNotes, spanOmitted                                int
	recordMaxNS                                           int64
	crossing                                              int
	inFlight                                              int
	writerBins                                            [boundaries]Histogram
	clock                                                 ClockStats
	lastClock                                             ClockSample
	clockNotes                                            [keptIntervals]ClockInterval
	clockKept, clockOmitted                               int
	activity                                              *[activitySeconds]DanmakuCounts
	activityOmitted                                       int
	buffer                                                BufferInterval
	buffers                                               [keptIntervals]BufferInterval
	bufferKept, bufferOmitted, bufferViews, bufferedViews int
	lastNonBuffer, observedBufferNS, possibleBufferNS     int64
	frames                                                FrameClockStats
}

type Counters struct {
	Histogram  Histogram `json:"call_duration_bins"`
	GapBins    Histogram `json:"completion_gap_bins"`
	FirstNS    int64     `json:"first_completion_ns"`
	LastNS     int64     `json:"last_completion_ns"`
	Calls      int       `json:"calls"`
	FirstSOKNS int64     `json:"first_s_ok_ns"`
	LastSOKNS  int64     `json:"last_s_ok_ns"`
	SOK        int       `json:"s_ok"`
	LongCalls  int       `json:"calls_at_least_100ms"`
	MaxNS      int64     `json:"max_ns"`
	LongGaps   int       `json:"completion_gaps_at_least_100ms"`
	MaxGapNS   int64     `json:"max_completion_gap_ns"`
	OutOfOrder int       `json:"out_of_order_completions"`
}

type Event struct {
	Stage                string       `json:"stage"`
	Resource             uint64       `json:"resource,omitempty"`
	StartNS              int64        `json:"start_ns"`
	EndNS                int64        `json:"end_ns"`
	PreviousCompletionNS int64        `json:"prior_completion_ns,omitempty"`
	Result               uint32       `json:"result"`
	Danmaku              *NearDanmaku `json:"nearby_danmaku,omitempty"`
}

type WriterEvent struct {
	Engine            uint64               `json:"engine"`
	Resource          uint64               `json:"resource"`
	SeekGeneration    Generation           `json:"seek_request_generation"`
	StartNS           int64                `json:"acquire_enter_ns"`
	AtNS              [boundaries]int64    `json:"acquire_return_transfer_enter_transfer_return_release_enter_release_return_ns"`
	AcquiredHR        uint32               `json:"acquire_hresult"`
	TransferHR        uint32               `json:"transfer_hresult"`
	ReleaseHR         uint32               `json:"release_hresult"`
	Injected          bool                 `json:"injected"`
	Paired            bool                 `json:"paired"`
	RendererAtAcquire ReaderKeyObservation `json:"renderer_at_acquire,omitzero"`
}

type Report struct {
	WriterBins         [boundaries]Histogram `json:"writer_acquire_pre_mf_post_release_bins"`
	BoundaryExcluded   int                   `json:"boundary_excluded"`
	InFlight           int                   `json:"in_flight_at_end"`
	Stages             map[string]Counters   `json:"stages"`
	WriterAttempts     int                   `json:"writer_attempts"`
	LongWriterHolds    int                   `json:"writer_holds_at_least_100ms"`
	UnknownWriterHolds int                   `json:"unknown_writer_holds"`
	Injected           int                   `json:"injected"`
	LastWriterNS       int64                 `json:"last_writer_ns"`
	Writers            []WriterEvent         `json:"writer_intervals"`
	WriterOmitted      int                   `json:"omitted_writer_intervals"`
	Events             []Event               `json:"slow_stage_and_gap_intervals"`
	EventOmitted       int                   `json:"omitted_stage_intervals"`
	Flight             *FlightReport         `json:"warm_present_context,omitempty"`
	MaxRecordNS        int64                 `json:"max_record_completion_cost_ns"`
}

var stageNames = [stageCount]string{"native-view", "overlay-scene", "mf-tick", "renderer-read-key", "dxgi-present",
	"first-presented", "startup-seek", "seek", "new-surface", "resize-observed", "close", "danmaku-work", "comment-install", "renderer-release-key", "cpu-video-readback"}

func Start() *Recorder { return start(false, false) }

func StartGuest() *Recorder { return start(true, false) }

func StartGuestFlight() *Recorder { return start(true, true) }

func start(guest, flight bool) *Recorder {
	r := &Recorder{origin: time.Now(), guest: guest}
	if flight {
		r.flight = new(flightRecorder)
	}
	if guest {
		for i := range r.meters {
			r.meters[i].activity = new([activitySeconds]DanmakuCounts)
		}
	}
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
	out := r.meters[0].report()
	out.Flight = r.flight.report(r.meters[0].stages[Present].OutOfOrder != 0)
	return out
}

func (m *phaseMeter) report() Report {
	out := Report{Stages: make(map[string]Counters, stageCount),
		WriterAttempts: m.writerCount, LongWriterHolds: m.writerLong, UnknownWriterHolds: m.writerUnknown,
		Injected: m.injected, LastWriterNS: m.lastWriterNS, WriterOmitted: m.writerOmitted, EventOmitted: m.spanOmitted,
		MaxRecordNS: m.recordMaxNS, WriterBins: m.writerBins, BoundaryExcluded: m.crossing, InFlight: m.inFlight}
	for i, counts := range m.stages {
		out.Stages[stageNames[i]] = counts
	}
	out.Writers = append([]WriterEvent{}, m.writers[:m.writerNotes]...)
	out.Events = append([]Event{}, m.spans[:m.spanNotes]...)
	for i := range out.Events {
		e := &out.Events[i]
		if e.PreviousCompletionNS != 0 {
			e.Danmaku = m.nearDanmaku(e.PreviousCompletionNS, e.EndNS)
		}
	}
	return out
}

func (r *Recorder) now() int64 { return time.Since(r.origin).Nanoseconds() }

type Span struct {
	r           *Recorder
	stage       Stage
	resource    uint64
	start       int64
	phase       int
	flightToken int
}

func Begin(stage Stage, resource uint64) Span {
	return begin(current.Load(), stage, resource, 0)
}

func begin(r *Recorder, stage Stage, resource uint64, renderer uintptr) Span {
	if r == nil {
		return Span{}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.stopped || r.phase >= len(r.meters) {
		return Span{}
	}
	if r.guest && stage == Present && (r.renderer == 0 || r.renderer != renderer) {
		return Span{}
	}
	if r.guest && r.activeFlight() != nil && stage == Tick && r.engine != resource {
		return Span{}
	}
	if (stage == ReadRelease || stage == Readback) && r.flight == nil {
		return Span{}
	}
	if r.guest && (stage == ReadKey || stage == ReadRelease || stage == Readback) && !r.targetResource(resource) {
		return Span{}
	}
	r.meters[r.phase].inFlight++
	start := r.now()
	if stage == ReadKey || stage == ReadRelease {
		if state := r.readerKey(resource); state != nil {
			state.begin(stage, start)
		}
	}
	return Span{r: r, stage: stage, resource: resource, start: start, phase: r.phase, flightToken: r.activeFlight().begin(start)}
}

func (s Span) End(hr uintptr) {
	if s.r == nil {
		return
	}
	s.r.recordPhase(s.phase, s.stage, s.resource, s.start, s.r.now(), uint32(hr), true, s.flightToken)
}

func (r *Recorder) record(stage Stage, resource uint64, start, end int64, hr uint32) {
	r.recordPhase(0, stage, resource, start, end, hr, false, 0)
}

func (r *Recorder) recordPhase(phase int, stage Stage, resource uint64, start, end int64, hr uint32, tracked bool, flightToken int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.stopped {
		return
	}
	if flightToken != 0 {
		defer r.flight.release(flightToken)
	}
	m := &r.meters[phase]
	if tracked && (stage == ReadKey || stage == ReadRelease) {
		if state := r.readerKey(resource); state != nil {
			state.end(stage, start, end, hr)
		}
	}
	if tracked {
		m.inFlight--
	}
	if phase != r.phase {
		m.crossing++
		return
	}
	c := &m.stages[stage]
	if c.Calls == 0 {
		c.FirstNS = end
	}
	c.LastNS = max(c.LastNS, end)
	c.Calls++
	if hr == 0 {
		if c.SOK == 0 {
			c.FirstSOKNS = end
		}
		c.LastSOKNS = max(c.LastSOKNS, end)
		c.SOK++
	}
	dt := end - start
	c.Histogram.add(dt)
	c.MaxNS = max(c.MaxNS, dt)
	if dt >= int64(longInterval) {
		c.LongCalls++
	}
	// Compare successful Present returns, and view/overlay completions only.
	// The enclosing run may include pause, occlusion or deliberate teardown.
	var previous int64
	if stage == View || stage == Overlay || stage == Present && hr == 0 {
		previous = m.gap[stage]
		if end < previous {
			c.OutOfOrder++
			previous = 0
		} else if previous != 0 {
			gap := end - previous
			c.GapBins.add(gap)
			c.MaxGapNS = max(c.MaxGapNS, gap)
			if gap >= int64(longInterval) {
				c.LongGaps++
			}
			if gap < int64(longInterval) {
				previous = 0
			}
		}
		m.gap[stage] = max(m.gap[stage], end)
	}
	if dt >= int64(longInterval) || previous != 0 {
		if m.spanNotes < len(m.spans) {
			m.spans[m.spanNotes] = Event{Stage: stageNames[stage], Resource: resource, StartNS: start, EndNS: end, PreviousCompletionNS: previous, Result: hr}
			m.spanNotes++
		} else {
			m.spanOmitted++
		}
	}
	if f := r.activeFlight(); f != nil {
		var gapFrom int64
		if stage == Present {
			gapFrom = previous
		}
		r.addFlight(f, flightRow{stage: stage, resource: resource, start: start, end: end, result: hr}, gapFrom)
	}
	m.recordMaxNS = max(m.recordMaxNS, r.now()-end)
}

type Writer struct {
	r           *Recorder
	event       WriterEvent
	seen        uint8
	phase       int
	tracked     bool
	flightToken int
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
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.stopped || r.phase >= len(r.meters) || r.guest && (r.engine != engine || !r.targetResource(resource)) {
		return Writer{}
	}
	r.meters[r.phase].inFlight++
	event := WriterEvent{Engine: engine, Resource: resource, SeekGeneration: generation}
	if state := r.readerKey(resource); state != nil {
		event.RendererAtAcquire = *state
		if event.RendererAtAcquire.State == "" {
			event.RendererAtAcquire.State = "unobserved"
		}
	}
	event.StartNS = r.now()
	return Writer{r: r, phase: r.phase, tracked: true, flightToken: r.activeFlight().begin(event.StartNS), event: event}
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

func (w *Writer) End() {
	if w.r != nil {
		w.endAt(w.r.now())
	}
}

func (w *Writer) endAt(end int64) {
	r := w.r
	event := w.event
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
	if w.flightToken != 0 {
		defer r.flight.release(w.flightToken)
	}
	m := &r.meters[w.phase]
	if w.tracked {
		m.inFlight--
	}
	if w.phase != r.phase {
		m.crossing++
		return
	}
	m.writerCount++
	m.lastWriterNS = end
	if !event.Paired {
		m.writerUnknown++
	} else {
		previous := event.StartNS
		for i, at := range event.AtNS {
			m.writerBins[i].add(at - previous)
			previous = at
		}
	}
	hold := event.Paired && event.AtNS[ReleaseReturn]-event.AtNS[Acquired] >= int64(longInterval)
	if hold {
		m.writerLong++
	}
	if event.Injected {
		m.injected++
	}
	// Fast, ordinary transfers are represented by the totals. Retain
	// anomalous attempts and successful long holds for explicit joins.
	if hold || event.Injected || !event.Paired || event.TransferHR != 0 ||
		end-event.StartNS >= int64(longInterval) {
		if m.writerNotes < len(m.writers) {
			m.writers[m.writerNotes] = event
			m.writerNotes++
		} else {
			m.writerOmitted++
		}
	}
	if f := r.activeFlight(); f != nil {
		r.addFlight(f, flightRow{stage: flightWriter, resource: event.Resource, start: event.StartNS, end: end, writer: event}, 0)
	}
	m.recordMaxNS = max(m.recordMaxNS, r.now()-end)
}
