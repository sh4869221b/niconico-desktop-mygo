//go:build mygo_mf_stage_diag

package mfstage

import (
	"sort"
	"sync"
	"sync/atomic"
	"time"
)

const Enabled = true

const (
	warmFrom  = 10 * time.Second
	warmTo    = 210 * time.Second
	focusFrom = 118 * time.Second
	focusTo   = 122 * time.Second

	contextTail = int64(250 * time.Millisecond)
	longGap     = int64(100 * time.Millisecond)
	contextRows = 4096
	keptGaps    = 16
)

var current atomic.Pointer[Recorder]

var names = [stageCount]string{
	"native_view", "ui_prepare", "comment_install", "danmaku", "text_measure_miss",
	"lane_place", "comment_panel", "comment_follow", "comment_row",
	"mf_tick", "mf_writer_acquire", "mf_transfer", "mf_writer_release",
	"renderer_draw", "renderer_reader_acquire", "renderer_reader_release",
	"dxgi_latency_take", "dxgi_latency_wait", "display_wait", "present",
	"mf_waiting_state", "mf_buffering_notification",
	"comment_prewarm",
}

type Recorder struct {
	comments                    *commentWindows
	origin                      time.Time
	window                      uintptr // equality only, never included in the report
	mu                          sync.Mutex
	warm                        atomic.Bool
	ended                       bool
	boundEngine, boundRenderer  bool
	windowEntered, windowExited bool
	reason                      string
	entry, exit, media          sample
	geometry                    Geometry
	picture                     [2]uint32
	// Buffer state is recorded as independent transitions, even before warm-up.
	waiting, buffering         bool
	waitingFrom, bufferingFrom int64
	waitingNS, bufferingNS     int64
	totals                     [stageCount]stageStats
	intervals, focus           histogram
	prior                      sample
	priorPresent               int64
	firstPresent               int64
	saved, next                int
	rows                       [contextRows]row
	lostEnd                    int64
	lastRecorded               int64
	async                      [stageCount]int64
	gaps                       [keptGaps]gap
	gapCount                   int
	nextSeal                   int64
}

type sample struct {
	NS      int64 `json:"ns"`
	MediaMS int64 `json:"media_ms"`
}

type stageStats struct {
	cost             histogram
	calls, zero, one int
}

type row struct {
	stage      Stage
	start, end int64
	result     uint32
}

type overlap struct {
	Count int   `json:"count"`
	NS    int64 `json:"overlap_ns"`
	MaxNS int64 `json:"max_overlap_ns"`
	Zero  int   `json:"result_zero"`
	One   int   `json:"result_one"`
}

type gap struct {
	StartNS   int64              `json:"start_ns"`
	EndNS     int64              `json:"end_ns"`
	Before    sample             `json:"previous_present_clock_sample"`
	After     sample             `json:"current_present_clock_sample"`
	Waiting   bool               `json:"mf_waiting_at_end"`
	Buffering bool               `json:"mf_buffering_notification_active_at_end"`
	Complete  bool               `json:"context_complete"`
	Parts     map[string]overlap `json:"observed_stages"`
	sealed    bool
}

type Span struct {
	r     *Recorder
	stage Stage
	start int64
}

func Start(window uintptr) *Recorder                  { return start(window, false) }
func StartCommentComparison(window uintptr) *Recorder { return start(window, true) }

func start(window uintptr, comparison bool) *Recorder {
	if window == 0 {
		return nil
	}
	r := &Recorder{origin: time.Now(), window: window}
	if comparison {
		r.comments = &commentWindows{}
	}
	if !current.CompareAndSwap(nil, r) {
		return nil
	}
	return r
}

func Current() *Recorder { return current.Load() }

func BindEngine() *Recorder {
	r := Current()
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.ended {
		return nil
	}
	if r.boundEngine {
		r.abortLocked("engine-changed")
		return nil
	}
	r.boundEngine = true
	return r
}

// BindRenderer is called once per renderer instance. A renderer replacement
// makes the run ineligible, even when it uses the same surface HWND.
func (r *Recorder) BindRenderer(root uintptr) bool {
	if r == nil || root == 0 || root != r.window {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.ended {
		return false
	}
	if r.boundRenderer {
		r.abortLocked("renderer-changed")
		return false
	}
	r.boundRenderer = true
	return true
}

func (r *Recorder) MatchesWindow(root uintptr) bool {
	return r != nil && root != 0 && root == r.window
}

func (r *Recorder) now() int64 { return time.Since(r.origin).Nanoseconds() }

func Begin(stage Stage) Span { return Current().Begin(stage) }

func (r *Recorder) Begin(stage Stage) Span {
	if r == nil || (!r.warm.Load() && !(r.comments != nil && stage == Present)) {
		return Span{}
	}
	s := Span{r, stage, r.now()}
	if asyncStage(stage) {
		r.mu.Lock()
		r.async[stage] = s.start
		r.mu.Unlock()
	}
	return s
}

func asyncStage(stage Stage) bool {
	return stage == LatencyWait || stage == DisplayWait || stage == Present
}

func (s Span) End(result uintptr) {
	if s.r != nil {
		s.r.record(row{s.stage, s.start, s.r.now(), uint32(result)})
	}
}

func (r *Recorder) Picture(width, height uint32, hr uintptr) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.ended {
		return
	}
	if hr != 0 || width == 0 || height == 0 {
		if r.windowEntered {
			r.abortLocked("decoded-size-unknown")
		}
		return
	}
	size := [2]uint32{width, height}
	if r.windowEntered && size != r.picture {
		r.abortLocked("decoded-size-changed")
		return
	}
	r.picture = size
}

func (r *Recorder) Observe(position time.Duration, confirmed, paused bool, g Geometry) {
	if r != nil {
		r.observe(r.now(), position, confirmed, paused, g)
	}
}

func (r *Recorder) observe(at int64, position time.Duration, confirmed, paused bool, g Geometry) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.ended || !confirmed {
		return
	}
	point := sample{at, position.Milliseconds()}
	if r.comments != nil {
		r.comments.observe(point)
	}
	if !r.windowEntered {
		if position >= warmTo {
			r.abortLocked("measurement-window-missed")
			return
		}
		if position < warmFrom || r.picture == [2]uint32{} || !r.boundRenderer {
			return
		}
		if position > warmFrom+time.Second {
			r.abortLocked("measurement-start-missed")
			return
		}
		r.windowEntered = true
		r.entry, r.geometry = point, g
		if r.waiting {
			r.waitingFrom = at
		}
		if r.buffering {
			r.bufferingFrom = at
		}
		r.warm.Store(true)
	}
	if paused || r.geometry != g || (r.media.NS != 0 && point.MediaMS < r.media.MediaMS) {
		r.abortLocked("playback-or-geometry-changed")
		return
	}
	r.media = point
	if position >= warmTo {
		r.exit, r.windowExited = point, true
		r.finishLocked(at)
	}
}

// Signal receives the existing MF callback state, rather than polling the
// media engine from another thread or sampling only when a view is drawn.
func (r *Recorder) Signal(stage Stage, on bool) {
	if r != nil {
		r.signal(r.now(), stage, on)
	}
}

func (r *Recorder) signal(at int64, stage Stage, on bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.ended {
		return
	}
	state, from, total := &r.waiting, &r.waitingFrom, &r.waitingNS
	if stage == MFBuffering {
		state, from, total = &r.buffering, &r.bufferingFrom, &r.bufferingNS
	}
	if *state == on {
		return
	}
	*state = on
	if !r.windowEntered {
		return
	}
	var result uint32
	if on {
		*from = at
		result = 1
	} else {
		*total += max(0, at-*from)
		*from = 0
	}
	r.addLocked(row{stage, at, at, result})
}

func (r *Recorder) record(v row) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if asyncStage(v.stage) && r.async[v.stage] == v.start {
		r.async[v.stage] = 0
	}
	if !r.ended && r.comments != nil && v.stage == Present && v.result == 0 && v.end >= v.start {
		r.comments.present(v.end)
	}
	if r.ended || !r.windowEntered || v.start < r.entry.NS || v.end < v.start {
		return
	}
	r.addLocked(v)
	if v.stage == Present && v.result == 0 {
		r.success(v.end)
	}
}

func (r *Recorder) addLocked(v row) {
	m := &r.totals[v.stage]
	m.calls++
	switch v.result {
	case 0:
		m.zero++
	case 1:
		m.one++
	}
	m.cost.add(time.Duration(v.end - v.start))
	if r.saved == len(r.rows) {
		r.lostEnd = max(r.lostEnd, r.rows[r.next].end)
	} else {
		r.saved++
	}
	r.rows[r.next] = v
	r.next = (r.next + 1) % len(r.rows)
	r.lastRecorded = max(r.lastRecorded, v.end)
	if r.nextSeal != 0 && r.lastRecorded >= r.nextSeal {
		r.seal(r.lastRecorded, false)
	}
}

func (r *Recorder) success(at int64) {
	if r.priorPresent == 0 {
		r.firstPresent = at
	} else if at < r.priorPresent {
		r.abortLocked("present-order-changed")
		return
	} else {
		gapNS := at - r.priorPresent
		r.intervals.add(time.Duration(gapNS))
		if r.prior.MediaMS >= focusFrom.Milliseconds() && r.media.MediaMS < focusTo.Milliseconds() {
			r.focus.add(time.Duration(gapNS))
		}
		if gapNS >= longGap {
			r.keep(gap{StartNS: r.priorPresent, EndNS: at, Before: r.prior, After: r.media,
				Waiting: r.waiting, Buffering: r.buffering})
		}
	}
	r.priorPresent, r.prior = at, r.media
}

// Keep a fixed number of the longest gaps and exact all-gap denominators.
// This reuses the previous priority recorder's longest-first policy.
func (r *Recorder) keep(g gap) {
	slot := r.gapCount
	if slot < len(r.gaps) {
		r.gapCount++
	} else {
		slot = 0
		for i, p := range r.gaps {
			q := r.gaps[slot]
			if p.EndNS-p.StartNS < q.EndNS-q.StartNS ||
				p.EndNS-p.StartNS == q.EndNS-q.StartNS && p.StartNS > q.StartNS {
				slot = i
			}
		}
		p := r.gaps[slot]
		if g.EndNS-g.StartNS <= p.EndNS-p.StartNS {
			return
		}
	}
	r.gaps[slot] = g
	due := g.EndNS + contextTail
	if r.nextSeal == 0 || due < r.nextSeal {
		r.nextSeal = due
	}
}

func (r *Recorder) seal(at int64, force bool) {
	r.nextSeal = 0
	for i := range r.gapCount {
		g := &r.gaps[i]
		if g.sealed {
			continue
		}
		due := g.EndNS + contextTail
		if !force && due > at {
			if r.nextSeal == 0 || due < r.nextSeal {
				r.nextSeal = due
			}
			continue
		}
		g.sealed = true
		g.Complete = r.lostEnd <= g.StartNS && at >= due && g.StartNS >= r.entry.NS
		for _, start := range r.async {
			if start != 0 && start < g.EndNS {
				g.Complete = false
			}
		}
		pieces := [stageCount]overlap{}
		for i := range r.saved {
			v := r.rows[i]
			ns := min(v.end, g.EndNS) - max(v.start, g.StartNS)
			transition := v.stage == MFWaiting || v.stage == MFBuffering
			if ns <= 0 && !(transition && v.start > g.StartNS && v.start <= g.EndNS) {
				continue
			}
			p := &pieces[v.stage]
			p.Count++
			p.NS += max(0, ns)
			p.MaxNS = max(p.MaxNS, ns)
			switch v.result {
			case 0:
				p.Zero++
			case 1:
				p.One++
			}
		}
		g.Parts = make(map[string]overlap)
		for j, p := range pieces {
			if p.Count != 0 {
				g.Parts[names[j]] = p
			}
		}
	}
}

func (r *Recorder) Abort(reason string) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.abortLocked(reason)
}

func (r *Recorder) abortLocked(reason string) {
	if !r.ended {
		r.reason = reason
		r.finishLocked(r.now())
	}
}

func (r *Recorder) finishLocked(at int64) {
	r.ended = true
	r.warm.Store(false)
	r.seal(at, true)
	if r.waitingFrom != 0 {
		r.waitingNS += max(0, at-r.waitingFrom)
	}
	if r.bufferingFrom != 0 {
		r.bufferingNS += max(0, at-r.bufferingFrom)
	}
}

type stageReport struct {
	Calls int             `json:"calls"`
	Zero  int             `json:"result_zero"`
	One   int             `json:"result_one"`
	Cost  intervalSummary `json:"duration"`
}

type Report struct {
	FirstConfirmedNS       int64                  `json:"first_confirmed_ns,omitempty"`
	FirstComparedPresentNS int64                  `json:"first_compared_present_ns,omitempty"`
	CommentWindows         []commentWindowReport  `json:"comment_windows,omitempty"`
	FirstConfirmedMS       *int64                 `json:"first_confirmed_media_ms,omitempty"`
	Complete               bool                   `json:"complete"`
	Reason                 string                 `json:"reason"`
	Entry                  sample                 `json:"first_warm_clock_sample"`
	Exit                   sample                 `json:"last_warm_clock_sample"`
	Geometry               Geometry               `json:"geometry"`
	DecodedWH              [2]uint32              `json:"mf_decoded_width_height"`
	FirstWarmPresentNS     int64                  `json:"first_warm_present_ns"`
	LastWarmPresentNS      int64                  `json:"last_warm_present_ns"`
	PresentIntervals       intervalSummary        `json:"present_intervals"`
	FocusIntervals         intervalSummary        `json:"present_intervals_118_to_122"`
	Stages                 map[string]stageReport `json:"stages"`
	WaitingNS              int64                  `json:"mf_waiting_state_ns"`
	BufferingNS            int64                  `json:"mf_buffering_notification_ns"`
	Gaps                   []gap                  `json:"retained_long_gaps"`
	OmittedGaps            int                    `json:"omitted_long_gaps"`
}

func (r *Recorder) Stop() Report {
	current.CompareAndSwap(r, nil)
	r.mu.Lock()
	defer r.mu.Unlock()
	r.abortLocked("measurement-ended-before-window")
	complete := r.windowExited && r.intervals.count > 0
	reason := r.reason
	if r.windowExited && !complete {
		reason = "no-present-intervals"
	}
	out := Report{
		Complete: complete, Reason: reason, Entry: r.entry, Exit: r.exit, Geometry: r.geometry, DecodedWH: r.picture,
		FirstWarmPresentNS: r.firstPresent, LastWarmPresentNS: r.priorPresent,
		PresentIntervals: r.intervals.timing(), FocusIntervals: r.focus.timing(),
		WaitingNS: r.waitingNS, BufferingNS: r.bufferingNS,
		Gaps:        append([]gap(nil), r.gaps[:r.gapCount]...),
		OmittedGaps: r.intervals.gaps - r.gapCount, Stages: make(map[string]stageReport, stageCount),
	}
	for i, m := range &r.totals {
		if m.calls == 0 {
			continue
		}
		out.Stages[names[i]] = stageReport{m.calls, m.zero, m.one, m.cost.timing()}
	}
	if r.comments != nil {
		out.CommentWindows = r.comments.report()
		out.FirstConfirmedNS = r.comments.firstConfirmedNS
		out.FirstComparedPresentNS = r.comments.firstPresentNS
		if r.comments.firstSet {
			out.FirstConfirmedMS = &r.comments.firstMS
		}
	}
	sort.Slice(out.Gaps, func(i, j int) bool { return out.Gaps[i].StartNS < out.Gaps[j].StartNS })
	return out
}
