package main

import (
	"math"
	"net/http"
	"slices"
	"strings"
)

const hlsCoveragePlaylists = 16
const hlsCoverageSegments = 1024

type hlsSegmentRef struct {
	token         string // relay authorization token, never exported
	first, last   int64  // -1 for an entire resource
	discontinuity bool
}

type hlsCoveragePlaylist struct {
	id         int
	extent     hlsPlaylistExtent
	refs       []hlsSegmentRef
	attempts   int
	completed  []int
	conflicted bool
	clock      *hlsFMP4
}

type hlsCoverageMatch struct {
	playlist  *hlsCoveragePlaylist
	index     int
	ambiguous bool
}

type hlsPlaylistCoverage struct {
	PlaylistID       int             `json:"playlist_id"`
	Track            string          `json:"track"`
	Sequence         uint64          `json:"media_sequence"`
	Listed           int             `json:"listed_segments"`
	MatchedAttempts  int             `json:"matched_get_attempts"`
	CompleteDistinct int             `json:"distinct_complete_segments"`
	RepeatedComplete int             `json:"repeated_complete_responses"`
	MissingIntervals [][2]uint64     `json:"without_complete_response_intervals,omitempty"`
	IntervalOverflow bool            `json:"interval_overflow"`
	Changed          bool            `json:"playlist_changed"`
	Clock            *hlsFMP4Summary `json:"fmp4_clock,omitempty"`
}

// Only finite media playlists with resolvable segment entries are indexed.
// A repeated resource is distinguishable only by its declared byte span.
func hlsCoverageRefs(body string, extent hlsPlaylistExtent, tokenize func(string) string) []hlsSegmentRef {
	if extent.Segments > hlsCoverageSegments || !extent.EndList || !extent.DurationOK ||
		uint64(extent.Segments-1) > math.MaxUint64-extent.Sequence {
		return nil
	}
	refs := make([]hlsSegmentRef, 0, extent.Segments)
	var pendingRange string
	var discontinuity bool
	for line := range strings.SplitSeq(body, "\n") {
		line = strings.TrimSpace(line)
		switch {
		case line == "#EXT-X-DISCONTINUITY":
			discontinuity = true
		case strings.HasPrefix(line, "#EXT-X-BYTERANGE:"):
			if pendingRange != "" {
				return nil
			}
			pendingRange = strings.TrimPrefix(line, "#EXT-X-BYTERANGE:")
			if pendingRange == "" {
				return nil
			}
		case line == "" || strings.HasPrefix(line, "#"):
		default:
			ref := hlsSegmentRef{token: tokenize(line), first: -1, last: -1, discontinuity: discontinuity}
			discontinuity = false
			if ref.token == "" {
				return nil
			}
			if pendingRange != "" {
				size, start, explicit := strings.Cut(pendingRange, "@")
				length := hlsRangeNumber(size)
				if length == nil || *length == 0 {
					return nil
				}
				if explicit {
					offset := hlsRangeNumber(start)
					if offset == nil {
						return nil
					}
					ref.first = *offset
				} else {
					if len(refs) == 0 {
						return nil
					}
					prev := refs[len(refs)-1]
					if prev.token != ref.token || prev.last < 0 || prev.last == math.MaxInt64 {
						return nil
					}
					ref.first = prev.last + 1
				}
				if *length-1 > math.MaxInt64-ref.first {
					return nil
				}
				ref.last = ref.first + (*length - 1)
				pendingRange = ""
			}
			refs = append(refs, ref)
		}
	}
	if len(refs) != extent.Segments || pendingRange != "" {
		return nil
	}
	return refs
}

func (e *hlsTerminalEvidence) registerCoverage(token string, extent hlsPlaylistExtent, refs []hlsSegmentRef, plan *fmp4Plan) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if plan != nil && plan.state == "playlist-protection" {
		e.fmp4Protected = true
	}
	if old := e.coverageByPlaylist[token]; old != nil {
		if old.extent != extent || !slices.Equal(old.refs, refs) ||
			old.clock != nil && (plan == nil || old.clock.plan != *plan) {
			old.conflicted = true
			e.data.CoverageIncomplete = true
		}
		return
	}
	if refs == nil || len(e.coverage) == hlsCoveragePlaylists {
		e.data.CoverageIncomplete = true
		return
	}
	entry := &hlsCoveragePlaylist{id: len(e.coverage) + 1, extent: extent, refs: refs,
		completed: make([]int, len(refs))}
	if plan != nil {
		entry.clock = &hlsFMP4{plan: *plan, segments: make([]fmp4Ordinal, len(refs))}
	}
	if e.coverageByPlaylist == nil {
		e.coverageByPlaylist = make(map[string]*hlsCoveragePlaylist)
		e.coverageByResource = make(map[string][]hlsCoverageMatch)
	}
	e.coverage = append(e.coverage, entry)
	e.coverageByPlaylist[token] = entry
	for i, ref := range refs {
		e.coverageByResource[ref.token] = append(e.coverageByResource[ref.token], hlsCoverageMatch{playlist: entry, index: i})
	}
}

func (e *hlsTerminalEvidence) matchCoverage(method, token string, forwarded hlsByteRange) hlsCoverageMatch {
	if method != http.MethodGet {
		return hlsCoverageMatch{}
	}
	var match hlsCoverageMatch
	candidates := e.coverageByResource[token]
	for _, candidate := range candidates {
		entry := candidate.playlist
		ref := entry.refs[candidate.index]
		if entry.conflicted {
			// A reissued playlist changed its ordinals or resource identities.
			// Existing responses cannot resolve which declaration this GET uses.
			e.data.CoverageAmbiguous++
			return hlsCoverageMatch{ambiguous: true}
		}
		if ref.first >= 0 && (forwarded.First == nil || *forwarded.First != ref.first ||
			forwarded.Kind == "closed" && *forwarded.Last != ref.last) {
			continue
		}
		if match.playlist != nil {
			e.data.CoverageAmbiguous++
			return hlsCoverageMatch{ambiguous: true}
		}
		match = candidate
	}
	if match.playlist != nil {
		match.playlist.attempts++
	} else if len(candidates) > 0 {
		e.data.CoverageUnmapped++
	}
	return match
}

func recordCoverage(m hlsCoverageMatch, t *hlsRequestTrace) {
	if hlsResponseComplete(*t) && hlsResponseCovers(*t, m.playlist.refs[m.index]) {
		t.SegmentComplete = true
		m.playlist.completed[m.index]++
	}
}

func hlsResponseComplete(t hlsRequestTrace) bool {
	return t.CanceledNS == nil && t.Failure == "" && t.ReadErrorNS == nil && t.WriteErrorNS == nil &&
		t.ContentLength != nil && *t.ContentLength > 0 &&
		t.BytesRead == *t.ContentLength && t.BytesWritten == *t.ContentLength
}

func hlsResponseCovers(t hlsRequestTrace, ref hlsSegmentRef) bool {
	length := t.ContentLength
	if length == nil || *length <= 0 {
		return false
	}
	span := t.ReturnedRange
	switch {
	case ref.first >= 0:
		if t.UpstreamStatus != http.StatusPartialContent || span == nil || span.Kind != "closed" ||
			*span.First != ref.first || *span.Last != ref.last || *length-1 != ref.last-ref.first {
			return false
		}
	case t.UpstreamStatus == http.StatusPartialContent:
		if span == nil || span.Kind != "closed" || span.Total == nil ||
			*span.First != 0 || *span.Total != *length || *span.Last != *length-1 {
			return false
		}
	case t.UpstreamStatus != http.StatusOK || span == nil || span.Kind != "absent":
		return false
	}
	return true
}

func (e *hlsTerminalEvidence) playlistCoverage() []hlsPlaylistCoverage {
	var result []hlsPlaylistCoverage
	for _, p := range e.coverage {
		s := hlsPlaylistCoverage{PlaylistID: p.id, Track: p.extent.Track, Sequence: p.extent.Sequence,
			Listed: len(p.refs), MatchedAttempts: p.attempts, Changed: p.conflicted, Clock: p.fmp4Summary(e.fmp4Protected)}
		for i, n := range p.completed {
			if n > 0 {
				s.CompleteDistinct++
				s.RepeatedComplete += n - 1
				continue
			}
			ordinal := p.extent.Sequence + uint64(i)
			addHLSInterval(ordinal, &s.MissingIntervals, &s.IntervalOverflow)
		}
		result = append(result, s)
	}
	return result
}

func addHLSInterval(ordinal uint64, intervals *[][2]uint64, overflow *bool) {
	last := len(*intervals) - 1
	if !*overflow && last >= 0 && (*intervals)[last][1]+1 == ordinal {
		(*intervals)[last][1] = ordinal
	} else if len(*intervals) < hlsTimelineLimit {
		*intervals = append(*intervals, [2]uint64{ordinal, ordinal})
	} else {
		*overflow = true
	}
}
