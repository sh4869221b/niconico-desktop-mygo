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
	Readback
	Map
	RGBAAlloc
	RGBAConvert
	BitmapCopy
	UploadCreate
	UploadUpdate
	VideoReuse
	stageCount
)

var names = [stageCount]string{"view", "overlay", "present_s_ok", "mf_transfer", "readback", "readback_map", "rgba_alloc", "rgba_convert", "bitmap_copy", "upload_create", "upload_update", "video_reuse"}

// Series are bounded and contain only durations, result counts, and byte totals.
// Any overflow disqualifies the measurement.
const capacity = 4096

type Series struct {
	Count, Failed   int
	Bytes           uint64
	Intervals, Cost []time.Duration
	last            time.Time
}

type Recorder struct {
	mu                    sync.Mutex
	owner                 bool
	start, end            time.Time
	series                [stageCount]Series
	overflow              bool
	firstPTS, lastPTS     int64
	duplicates, rewinds   int
	width, height         int
	geometryChanged       bool
	bitmapID, bitmapFrame uint64
}

// Bitmap tracking is confined to the window thread. A frame that uploaded
// video cannot also be a retained-video sample if the renderer binds it again.
func (r *Recorder) markUpload(id, frame uint64) bool {
	if r.bitmapID != id {
		return false
	}
	r.bitmapFrame = frame
	return true
}

func (r *Recorder) markReuse(id, frame uint64) bool {
	return r.owner && r.bitmapFrame != frame && r.markUpload(id, frame)
}

func newRecorder(owner bool) *Recorder {
	r := &Recorder{owner: owner}
	for i := range r.series {
		r.series[i].Intervals = make([]time.Duration, 0, capacity)
		r.series[i].Cost = make([]time.Duration, 0, capacity)
	}
	return r
}

func (r *Recorder) record(stage Stage, start, at time.Time, bytes uint64, ok bool, pts int64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.start.IsZero() || !r.end.IsZero() || start.Before(r.start) || at.Before(start) {
		return
	}
	s := &r.series[stage]
	if s.Count+s.Failed >= capacity {
		r.overflow = true
		return
	}
	if !ok {
		s.Failed++
		return
	}
	if !s.last.IsZero() {
		s.Intervals = append(s.Intervals, at.Sub(s.last))
	}
	s.last = at
	s.Count++
	s.Bytes += bytes
	if stage != View && stage != Overlay && stage != Transfer && stage != VideoReuse {
		s.Cost = append(s.Cost, at.Sub(start))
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
	Overflow, GeometryChanged           bool
	FramebufferWidth, FramebufferHeight int
	FirstPTS100NS, LastPTS100NS         int64
	DuplicatePTS, RewoundPTS            int
}

func (r *Recorder) Start(at time.Time) {
	r.mu.Lock()
	r.start = at
	r.mu.Unlock()
}

func (r *Recorder) Finish(at time.Time) {
	r.mu.Lock()
	r.end = at
	r.mu.Unlock()
}

func (r *Recorder) Summary() Summary {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := Summary{Start: r.start, End: r.end, Stages: make(map[string]StageSummary, len(r.series)),
		Overflow: r.overflow, GeometryChanged: r.geometryChanged, FramebufferWidth: r.width,
		FramebufferHeight: r.height, FirstPTS100NS: r.firstPTS, LastPTS100NS: r.lastPTS,
		DuplicatePTS: r.duplicates, RewoundPTS: r.rewinds}
	seconds := r.end.Sub(r.start).Seconds()
	for i, s := range r.series {
		row := StageSummary{Count: s.Count, Failed: s.Failed, Bytes: s.Bytes, Interval: timing(s.Intervals), Call: timing(s.Cost)}
		if seconds > 0 {
			row.MBPerSec = float64(s.Bytes) / 1e6 / seconds
		}
		out.Stages[names[i]] = row
	}
	return out
}
