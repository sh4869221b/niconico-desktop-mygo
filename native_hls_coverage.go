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
	token       string // relay authorization token, never exported
	first, last int64  // -1 for an entire resource
}

type hlsCoveragePlaylist struct {
	id         int
	extent     hlsPlaylistExtent
	refs       []hlsSegmentRef
	attempts   int
	completed  []int
	conflicted bool
}

type hlsCoverageMatch struct {
	playlist *hlsCoveragePlaylist
	index    int
}

type hlsPlaylistCoverage struct {
	PlaylistID       int         `json:"playlist_id"`
	Track            string      `json:"track"`
	Sequence         uint64      `json:"media_sequence"`
	Listed           int         `json:"listed_segments"`
	MatchedAttempts  int         `json:"matched_get_attempts"`
	CompleteDistinct int         `json:"distinct_complete_segments"`
	RepeatedComplete int         `json:"repeated_complete_responses"`
	MissingIntervals [][2]uint64 `json:"without_complete_response_intervals,omitempty"`
	IntervalOverflow bool        `json:"interval_overflow"`
	Changed          bool        `json:"playlist_changed"`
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
	for line := range strings.SplitSeq(body, "\n") {
		line = strings.TrimSpace(line)
		switch {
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
			ref := hlsSegmentRef{token: tokenize(line), first: -1, last: -1}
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

func (e *hlsTerminalEvidence) registerCoverage(token string, extent hlsPlaylistExtent, refs []hlsSegmentRef) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if old := e.coverageByPlaylist[token]; old != nil {
		if old.extent != extent || !slices.Equal(old.refs, refs) {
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
	if e.coverageByPlaylist == nil {
		e.coverageByPlaylist = make(map[string]*hlsCoveragePlaylist)
		e.coverageByResource = make(map[string][]hlsCoverageMatch)
	}
	e.coverage = append(e.coverage, entry)
	e.coverageByPlaylist[token] = entry
	for i, ref := range refs {
		e.coverageByResource[ref.token] = append(e.coverageByResource[ref.token], hlsCoverageMatch{entry, i})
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
			return hlsCoverageMatch{}
		}
		if ref.first >= 0 && (forwarded.First == nil || *forwarded.First != ref.first ||
			forwarded.Kind == "closed" && *forwarded.Last != ref.last) {
			continue
		}
		if match.playlist != nil {
			e.data.CoverageAmbiguous++
			return hlsCoverageMatch{}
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
	ref := m.playlist.refs[m.index]
	length := t.ContentLength
	if t.CanceledNS != nil || t.Failure != "" || t.ReadErrorNS != nil || t.WriteErrorNS != nil ||
		length == nil || *length <= 0 || t.BytesRead != *length || t.BytesWritten != *length {
		return
	}
	span := t.ReturnedRange
	switch {
	case ref.first >= 0:
		if t.UpstreamStatus != http.StatusPartialContent || span == nil || span.Kind != "closed" ||
			*span.First != ref.first || *span.Last != ref.last || *length-1 != ref.last-ref.first {
			return
		}
	case t.UpstreamStatus == http.StatusPartialContent:
		if span == nil || span.Kind != "closed" || span.Total == nil ||
			*span.First != 0 || *span.Total != *length || *span.Last != *length-1 {
			return
		}
	case t.UpstreamStatus != http.StatusOK || span == nil || span.Kind != "absent":
		return
	}
	t.SegmentComplete = true
	m.playlist.completed[m.index]++
}

func (e *hlsTerminalEvidence) playlistCoverage() []hlsPlaylistCoverage {
	var result []hlsPlaylistCoverage
	for _, p := range e.coverage {
		s := hlsPlaylistCoverage{PlaylistID: p.id, Track: p.extent.Track, Sequence: p.extent.Sequence,
			Listed: len(p.refs), MatchedAttempts: p.attempts, Changed: p.conflicted}
		for i, n := range p.completed {
			if n > 0 {
				s.CompleteDistinct++
				s.RepeatedComplete += n - 1
				continue
			}
			ordinal := p.extent.Sequence + uint64(i)
			last := len(s.MissingIntervals) - 1
			if !s.IntervalOverflow && last >= 0 && s.MissingIntervals[last][1]+1 == ordinal {
				s.MissingIntervals[last][1] = ordinal
			} else if len(s.MissingIntervals) < hlsTimelineLimit {
				s.MissingIntervals = append(s.MissingIntervals, [2]uint64{ordinal, ordinal})
			} else {
				s.IntervalOverflow = true
			}
		}
		result = append(result, s)
	}
	return result
}
