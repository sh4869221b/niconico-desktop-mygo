package mfownedperf

import (
	"slices"
	"sync"
	"time"
)

type Stage uint8

const (
	View Stage = iota
	Overlay
	Present
	Transfer
	Bridge
	ReaderCopy
	Adopt
	ForceSubmission
	EmptySubmission
	Drop
	MFTransferCall
	BufferStarted
	BufferEnded
	stageCount
)

var names = [stageCount]string{"view", "overlay", "present_s_ok", "mf_transfer", "bridge", "reader_copy", "adopt", "force_submission", "empty_damage_submission", "drop", "mf_transfer_call", "mf_buffering_started", "mf_buffering_ended"}

// Series are bounded and contain only durations, result counts, and byte totals.
// Any overflow disqualifies the measurement.
const capacity = 4096

type Series struct {
	Count, Failed          int
	Bytes                  uint64
	Intervals, Cost        []time.Duration
	last                   time.Time
	intervalBins, costBins histogram
}

// Quarter-millisecond upper-bound bins through 511.75 ms and one tail
// bin. The maximum and the count at or above 100 ms remain exact.
const bucketStep = 250 * time.Microsecond
const bucketCount = 2049

type histogram struct {
	bins        [bucketCount]uint32
	count, gaps int
	max         time.Duration
}

func (h *histogram) add(d time.Duration) {
	i := d / bucketStep
	if d%bucketStep != 0 {
		i++
	}
	h.bins[min(i, bucketCount-1)]++
	h.count++
	if d >= 100*time.Millisecond {
		h.gaps++
	}
	h.max = max(h.max, d)
}

func (h *histogram) percentile(percent int) float64 {
	rank := (percent*h.count + 99) / 100
	for i, n := range h.bins {
		rank -= int(n)
		if rank <= 0 {
			if i == bucketCount-1 {
				return milliseconds(h.max)
			}
			return milliseconds(min(time.Duration(i)*bucketStep, h.max))
		}
	}
	return 0
}

func (h *histogram) timing() Timing {
	if h.count == 0 {
		return Timing{}
	}
	return Timing{Samples: h.count, AtLeast100MS: h.gaps, P95MS: h.percentile(95),
		P99MS: h.percentile(99), MaxMS: milliseconds(h.max)}
}

func milliseconds(d time.Duration) float64 { return float64(d) / float64(time.Millisecond) }

type Recorder struct {
	mu                           sync.Mutex
	real                         bool
	window                       uintptr
	buffering, bufferedAtStart   bool
	bufferEvents                 int
	decodedWidth, decodedHeight  int
	decodedChanged               bool
	start, end                   time.Time
	series                       [stageCount]Series
	overflow                     bool
	firstPTS, lastPTS            int64
	duplicates, rewinds          int
	width, height                int
	geometryChanged              bool
	mfHardware, rendererHardware bool
}

func newRecorder() *Recorder {
	r := &Recorder{}
	for i := range r.series {
		r.series[i].Intervals = make([]time.Duration, 0, capacity)
		r.series[i].Cost = make([]time.Duration, 0, capacity)
	}
	return r
}

// BindWindow scopes renderer events to the player window. The handle stays
// in memory and is never included in the summary.
func (r *Recorder) BindWindow(window uintptr) bool {
	if window == 0 {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.window == 0 {
		r.window = window
	}
	return r.window == window
}

func (r *Recorder) record(stage Stage, start, at time.Time, bytes uint64, ok bool, pts int64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.recordLocked(stage, start, at, bytes, ok, pts)
}

func (r *Recorder) recordLocked(stage Stage, start, at time.Time, bytes uint64, ok bool, pts int64) {
	if r.start.IsZero() || !r.end.IsZero() || start.Before(r.start) || at.Before(start) {
		return
	}
	s := &r.series[stage]
	limit := capacity
	if r.real {
		limit = 200_000
	}
	if s.Count+s.Failed >= limit {
		r.overflow = true
		return
	}
	if !ok {
		s.Failed++
		return
	}
	if !s.last.IsZero() {
		if at.Before(s.last) {
			r.overflow = true
			return
		}
		if r.real {
			s.intervalBins.add(at.Sub(s.last))
		} else {
			s.Intervals = append(s.Intervals, at.Sub(s.last))
		}
	}
	s.last = at
	s.Count++
	s.Bytes += bytes
	if stage != View && stage != Overlay && stage != Transfer && stage != BufferStarted && stage != BufferEnded {
		if r.real {
			s.costBins.add(at.Sub(start))
		} else {
			s.Cost = append(s.Cost, at.Sub(start))
		}
	}
	if stage == Transfer {
		if s.Count == 1 {
			r.firstPTS = pts
		} else if pts == r.lastPTS {
			r.duplicates++
		} else if pts < r.lastPTS {
			r.rewinds++
		}
		r.lastPTS = pts
	}
}

type Timing struct {
	Samples, AtLeast100MS int
	P95MS, P99MS, MaxMS   float64
}

func timing(samples []time.Duration) Timing {
	out := Timing{Samples: len(samples)}
	if len(samples) == 0 {
		return out
	}
	slices.Sort(samples)
	for _, d := range samples {
		if d >= 100*time.Millisecond {
			out.AtLeast100MS++
		}
	}
	ms := func(d time.Duration) float64 { return float64(d) / float64(time.Millisecond) }
	out.P95MS = ms(samples[(95*len(samples)-1)/100])
	out.P99MS = ms(samples[(99*len(samples)-1)/100])
	out.MaxMS = ms(samples[len(samples)-1])
	return out
}

type StageSummary struct {
	Count, Failed  int
	Bytes          uint64
	MBPerSec       float64
	Interval, Call Timing
}

type Summary struct {
	Start, End                          time.Time
	Stages                              map[string]StageSummary
	MFHardware, RendererHardware        bool
	Overflow, GeometryChanged           bool
	DecodedWidth, DecodedHeight         int
	DecodedChanged                      bool
	BufferedAtStart, BufferedAtEnd      bool
	BufferEvents                        int
	FramebufferWidth, FramebufferHeight int
	FirstPTS100NS, LastPTS100NS         int64
	DuplicatePTS, RewoundPTS            int
}

func (r *Recorder) Start(at time.Time) {
	r.mu.Lock()
	r.start = at
	r.bufferedAtStart = r.buffering
	r.mu.Unlock()
}

func (r *Recorder) Finish(at time.Time) {
	r.mu.Lock()
	if !r.start.IsZero() && r.end.IsZero() {
		r.end = at
	}
	r.mu.Unlock()
}

func (r *Recorder) Summary() Summary {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := Summary{Start: r.start, End: r.end, Stages: make(map[string]StageSummary, len(r.series)),
		MFHardware: r.mfHardware, RendererHardware: r.rendererHardware, Overflow: r.overflow, GeometryChanged: r.geometryChanged, FramebufferWidth: r.width,
		FramebufferHeight: r.height, FirstPTS100NS: r.firstPTS, LastPTS100NS: r.lastPTS,
		DuplicatePTS: r.duplicates, RewoundPTS: r.rewinds,
		DecodedWidth: r.decodedWidth, DecodedHeight: r.decodedHeight, DecodedChanged: r.decodedChanged,
		BufferedAtStart: r.bufferedAtStart, BufferedAtEnd: r.buffering, BufferEvents: r.bufferEvents}
	seconds := r.end.Sub(r.start).Seconds()
	for i := range r.series {
		s := &r.series[i]
		row := StageSummary{Count: s.Count, Failed: s.Failed, Bytes: s.Bytes}
		if r.real {
			row.Interval, row.Call = s.intervalBins.timing(), s.costBins.timing()
		} else {
			row.Interval, row.Call = timing(s.Intervals), timing(s.Cost)
		}
		if seconds > 0 {
			row.MBPerSec = float64(s.Bytes) / 1e6 / seconds
		}
		out.Stages[names[i]] = row
	}
	return out
}
