package main

import (
	"math"
	"net/http"
	"strings"
)

const hlsClockInFlight = 8

type fmp4Plan struct {
	initRef hlsSegmentRef
	state   string
}

type hlsFMP4 struct {
	plan                         fmp4Plan
	init                         fmp4Init
	conflict                     bool
	segments                     []fmp4Ordinal
	unsupported, partial, capped int
}

type fmp4Ordinal struct {
	span     fmp4Span
	conflict bool
}

type hlsFMP4Response struct {
	entry  *hlsCoveragePlaylist
	index  int // -1 is the initialization section
	ref    hlsSegmentRef
	parser *fmp4Clock
}

type hlsFMP4Summary struct {
	State               string       `json:"state"`
	Timescale           uint32       `json:"ticks_per_second,omitempty"`
	Track               string       `json:"track,omitempty"`
	ClockOrdinals       int          `json:"clock_ordinals"`
	TimedOrdinals       int          `json:"ordinals_with_sample_timing"`
	UnsupportedBodies   int          `json:"unsupported_bodies"`
	PartialBodies       int          `json:"partial_bodies"`
	CappedBodies        int          `json:"capped_bodies"`
	ConflictingOrdinals int          `json:"conflicting_ordinals"`
	Missing             [][2]uint64  `json:"unknown_ordinal_intervals,omitempty"`
	MissingOverflow     bool         `json:"unknown_interval_overflow"`
	IntraBodyBackwards  int          `json:"within_response_base_rewinds"`
	AdjacentBackwards   int          `json:"adjacent_ordinal_base_rewinds"`
	BackwardsOrdinals   []uint64     `json:"rewind_ordinals,omitempty"`
	DeclaredRewinds     int          `json:"rewinds_at_declared_discontinuity"`
	First               *hlsFMP4Edge `json:"first_observed,omitempty"`
	Last                *hlsFMP4Edge `json:"last_observed,omitempty"`
	MaxBaseTicks        *int64       `json:"max_base_decode_ticks,omitempty"`
	MinPTSTicks         *int64       `json:"min_sample_pts_ticks,omitempty"`
	MaxPTSEndTicks      *int64       `json:"max_sample_pts_end_ticks,omitempty"`
	MaxDTSEndTicks      *int64       `json:"max_sample_dts_end_ticks,omitempty"`
}

type hlsFMP4Edge struct {
	Ordinal   uint64 `json:"ordinal"`
	BaseTicks int64  `json:"base_decode_ticks"`
}

func hlsSessionProtected(body string) bool {
	for line := range strings.SplitSeq(body, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "#EXT-X-SESSION-KEY:") {
			return true
		}
	}
	return false
}

func fmp4MapRef(attrs string, tokenize func(string) string) (hlsSegmentRef, bool) {
	ref := hlsSegmentRef{first: -1, last: -1}
	for attrs != "" {
		name, value, ok := strings.Cut(attrs, "=\"")
		if !ok {
			return ref, false
		}
		arg, rest, ok := strings.Cut(value, "\"")
		if !ok {
			return ref, false
		}
		switch name {
		case "URI":
			if ref.token != "" {
				return ref, false
			}
			ref.token = tokenize(arg)
			if ref.token == "" {
				return ref, false
			}
		case "BYTERANGE":
			size, offset, explicit := strings.Cut(arg, "@")
			length, start := hlsRangeNumber(size), hlsRangeNumber(offset)
			if ref.first >= 0 || !explicit || length == nil || start == nil ||
				*length == 0 || *length-1 > math.MaxInt64-*start {
				return ref, false
			}
			ref.first, ref.last = *start, *start+(*length-1)
		default:
			return ref, false
		}
		if rest == "" {
			break
		}
		if attrs, ok = strings.CutPrefix(rest, ","); !ok || attrs == "" {
			return ref, false
		}
	}
	return ref, ref.token != ""
}

func hlsFMP4Plan(body string, tokenize func(string) string) fmp4Plan {
	plan := fmp4Plan{}
	seenSegment := false
	for raw := range strings.SplitSeq(body, "\n") {
		line := strings.TrimSpace(raw)
		switch {
		case strings.HasPrefix(line, "#EXT-X-KEY:"):
			method := strings.TrimPrefix(line, "#EXT-X-KEY:")
			if method != "METHOD=NONE" {
				return fmp4Plan{state: "playlist-protection"}
			}
		case strings.HasPrefix(line, "#EXT-X-MAP:"):
			ref, ok := fmp4MapRef(strings.TrimPrefix(line, "#EXT-X-MAP:"), tokenize)
			if !ok || (plan.initRef.token != "" || seenSegment) && plan.initRef != ref {
				return fmp4Plan{state: "unsupported-init-mapping"}
			}
			plan.initRef = ref
		case line != "" && !strings.HasPrefix(line, "#"):
			seenSegment = true
		}
	}
	return plan
}

func (o *hlsRequestObservation) prepareFMP4(token string, res *http.Response) {
	e := o.owner
	if !e.fmp4Enabled || o.trace.Method != http.MethodGet ||
		res.Header.Get("Content-Encoding") != "" && res.Header.Get("Content-Encoding") != "identity" {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.fmp4Protected {
		return
	}
	if o.coverage.ambiguous {
		e.data.FMP4Ambiguous++
		return
	}
	var candidate hlsFMP4Response
	if p := o.coverage.playlist; p != nil {
		candidate = hlsFMP4Response{entry: p, index: o.coverage.index, ref: p.refs[o.coverage.index]}
	}
	for _, p := range e.coverage {
		if p.clock == nil || token != p.clock.plan.initRef.token ||
			!hlsResponseCovers(o.trace, p.clock.plan.initRef) {
			continue
		}
		if candidate.entry != nil && hlsResponseCovers(o.trace, candidate.ref) {
			e.data.FMP4Ambiguous++
			return
		}
		candidate = hlsFMP4Response{entry: p, index: -1, ref: p.clock.plan.initRef}
	}
	p := candidate.entry
	if p == nil || p.clock == nil || p.conflicted || p.clock.plan.state != "" {
		return
	}
	if !hlsResponseCovers(o.trace, candidate.ref) {
		p.clock.partial++
		return
	}
	if e.fmp4InFlight == hlsClockInFlight {
		p.clock.capped++
		return
	}
	e.fmp4InFlight++
	candidate.parser = newFMP4Clock(*o.trace.ContentLength, p.clock.init)
	o.fmp4 = &candidate
}

func (o *hlsRequestObservation) finishFMP4(t *hlsRequestTrace) {
	r := o.fmp4
	if r == nil {
		return
	}
	o.owner.fmp4InFlight--
	c := r.entry.clock
	if o.owner.fmp4Protected || r.entry.conflicted {
		return
	}
	if !hlsResponseComplete(*t) {
		c.partial++
		return
	}
	reader := r.parser
	reader.finish()
	if reader.failure == "box-cap" || reader.failure == "sample-cap" {
		c.capped++
		return
	}
	if reader.failure != "" {
		c.unsupported++
		return
	}
	init := reader.init
	if r.index == -1 {
		if init.track == 0 || init.scale == 0 || init.media == "" {
			c.unsupported++
		} else if c.init != (fmp4Init{}) && c.init != init {
			c.conflict = true
		} else {
			c.init = init
		}
		return
	}
	if c.plan.initRef.token != "" && init != (fmp4Init{}) {
		// A mapped media response with its own initialization is ambiguous.
		c.unsupported++
		return
	}
	span := reader.span
	if span.fragments == 0 || !reader.sawData {
		c.unsupported++
		return
	}
	cell := &c.segments[r.index]
	if old := cell.span; old != (fmp4Span{}) && old != span {
		sameBase := old.track == span.track && old.firstBase == span.firstBase && old.lastBase == span.lastBase &&
			old.maxBase == span.maxBase && old.fragments == span.fragments && old.backward == span.backward
		if !sameBase || old.timed == span.timed {
			cell.conflict = true
		} else if old.timed {
			return // retain the stronger observation when the default was unavailable on this request
		}
	}
	cell.span = span
}

func (p *hlsCoveragePlaylist) fmp4Summary(protected bool) *hlsFMP4Summary {
	c := p.clock
	if c == nil {
		return nil
	}
	s := &hlsFMP4Summary{State: c.plan.state, UnsupportedBodies: c.unsupported, PartialBodies: c.partial, CappedBodies: c.capped}
	switch {
	case protected:
		s.State = "playlist-protection"
	case p.conflicted || c.conflict:
		s.State = "ambiguous-init-or-playlist"
	}
	if s.State != "" {
		return s
	}
	s.State = "unscaled-or-unavailable"
	if c.init.track != 0 && c.init.scale != 0 && (p.extent.Track == "unknown-or-muxed" || p.extent.Track == c.init.media) {
		s.State, s.Timescale, s.Track = "scaled", c.init.scale, c.init.media
	}
	var previous *fmp4Span
	var track uint32
	for i, cell := range c.segments {
		ordinal := p.extent.Sequence + uint64(i)
		span := cell.span
		if cell.conflict {
			s.ConflictingOrdinals++
		}
		if cell.conflict || span.fragments == 0 || c.init.track != 0 && (span.track != c.init.track || s.Timescale == 0) {
			addHLSInterval(ordinal, &s.Missing, &s.MissingOverflow)
			previous = nil
			continue
		}
		if track != 0 && track != span.track {
			// IDs alone cannot attach clocks to a shared presentation timeline.
			return &hlsFMP4Summary{State: "ambiguous-track"}
		}
		track = span.track
		s.ClockOrdinals++
		s.IntraBodyBackwards += span.backward
		if s.First == nil {
			s.First = &hlsFMP4Edge{ordinal, span.firstBase}
		}
		s.Last = &hlsFMP4Edge{ordinal, span.lastBase}
		if s.Timescale > 0 && previous != nil && span.firstBase < previous.lastBase {
			s.AdjacentBackwards++
			if len(s.BackwardsOrdinals) < hlsTimelineLimit {
				s.BackwardsOrdinals = append(s.BackwardsOrdinals, ordinal)
			}
			if p.refs[i].discontinuity {
				s.DeclaredRewinds++
			}
		}
		previous = &span
		if s.MaxBaseTicks == nil || span.maxBase > *s.MaxBaseTicks {
			s.MaxBaseTicks = new(span.maxBase)
		}
		if span.timed && span.samples > 0 {
			s.TimedOrdinals++
			if s.MinPTSTicks == nil || span.firstPTS < *s.MinPTSTicks {
				s.MinPTSTicks = new(span.firstPTS)
			}
			if s.MaxPTSEndTicks == nil || span.endPTS > *s.MaxPTSEndTicks {
				s.MaxPTSEndTicks = new(span.endPTS)
			}
			if s.MaxDTSEndTicks == nil || span.endDTS > *s.MaxDTSEndTicks {
				s.MaxDTSEndTicks = new(span.endDTS)
			}
		}
	}
	if s.ClockOrdinals == 0 {
		s.State = "no-supported-fragment-clock"
	}
	return s
}
