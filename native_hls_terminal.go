package main

import (
	"math"
	"strconv"
	"strings"
	"sync"
	"time"
)

type hlsPlaylistExtent struct {
	Track                string `json:"track"`
	Segments             int    `json:"segments"`
	Sequence             uint64 `json:"media_sequence"`
	EndList              bool   `json:"endlist"`
	DurationOK           bool   `json:"duration_valid"`
	DurationMS           int64  `json:"extinf_total_ms"`
	ByteRanges           int    `json:"byterange_tags,omitempty"`
	Discontinuities      int    `json:"discontinuities,omitempty"`
	FirstDiscontinuityMS int64  `json:"first_discontinuity_declared_ms,omitempty"`
}

type hlsTerminalSnapshot struct {
	SnapshotNS         int64                 `json:"snapshot_ns"`
	Requests           uint64                `json:"request_count"`
	Active             []hlsRequestTrace     `json:"active_request_starts,omitempty"`
	Recent             []hlsRequestTrace     `json:"recent_completed_requests,omitempty"`
	Anomalies          []hlsRequestTrace     `json:"anomalous_requests,omitempty"`
	ActiveOverflow     bool                  `json:"active_request_overflow"`
	AnomalyOverflow    bool                  `json:"anomaly_overflow"`
	Drained            bool                  `json:"traced_requests_drained"`
	StopObservedNS     *int64                `json:"relay_stop_observed_ns,omitempty"`
	Playlists          []hlsPlaylistExtent   `json:"distinct_media_playlists"`
	PlaylistOverflow   bool                  `json:"media_playlist_overflow"`
	InFlight           int                   `json:"requests_in_flight"`
	TransportFailures  int                   `json:"upstream_transport_failures"`
	RejectedResponses  int                   `json:"upstream_rejected_responses"`
	LastRejectedStatus int                   `json:"last_upstream_rejected_status"`
	PlaylistFailures   int                   `json:"playlist_read_rewrite_or_write_failures"`
	MediaCopyFailures  int                   `json:"media_copy_failures"`
	Canceled           int                   `json:"canceled_requests"`
	Coverage           []hlsPlaylistCoverage `json:"playlist_transfer_coverage,omitempty"`
	CoverageIncomplete bool                  `json:"coverage_registry_incomplete"`
	CoverageAmbiguous  int                   `json:"ambiguous_segment_get_attempts"`
	CoverageUnmapped   int                   `json:"known_resource_unmapped_get_attempts"`
	FMP4Ambiguous      int                   `json:"ambiguous_fmp4_get_attempts,omitempty"`
}

type hlsTerminalEvidence struct {
	mu                 sync.Mutex
	data               hlsTerminalSnapshot
	origin             time.Time
	active             []hlsRequestTrace
	stopped            bool
	drained            chan struct{}
	coverage           []*hlsCoveragePlaylist
	coverageByPlaylist map[string]*hlsCoveragePlaylist
	coverageByResource map[string][]hlsCoverageMatch
	fmp4Enabled        bool
	fmp4Protected      bool
	fmp4InFlight       int
}

func (e *hlsTerminalEvidence) update(fn func(*hlsTerminalSnapshot)) {
	if e != nil {
		e.mu.Lock()
		fn(&e.data)
		e.mu.Unlock()
	}
}

func (e *hlsTerminalEvidence) snapshot() *hlsTerminalSnapshot {
	if e == nil {
		return nil
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	s := e.data
	if !e.origin.IsZero() {
		s.SnapshotNS = e.stamp()
	}
	s.Active = append([]hlsRequestTrace(nil), e.active...)
	s.Recent = append([]hlsRequestTrace(nil), s.Recent...)
	s.Anomalies = append([]hlsRequestTrace(nil), s.Anomalies...)
	sortHLSRequests(s.Recent)
	sortHLSRequests(s.Anomalies)
	s.Playlists = append([]hlsPlaylistExtent{}, s.Playlists...)
	s.Coverage = e.playlistCoverage()
	return &s
}

func (e *hlsTerminalEvidence) playlist(extent hlsPlaylistExtent) {
	if extent.Segments == 0 {
		return
	}
	e.update(func(s *hlsTerminalSnapshot) {
		for _, known := range s.Playlists {
			if extent == known {
				return
			}
		}
		if len(s.Playlists) == 16 {
			s.PlaylistOverflow = true
			return
		}
		s.Playlists = append(s.Playlists, extent)
	})
}

// summarizeHLSMedia measures declarations, not downloaded or decoded media.
// Nothing from URI lines is retained, including paths and their hashes.
func summarizeHLSMedia(body string) hlsPlaylistExtent {
	s := hlsPlaylistExtent{DurationOK: true}
	var total float64
	pending := false
	master := false
	for line := range strings.SplitSeq(body, "\n") {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "#EXT-X-STREAM-INF:"), strings.HasPrefix(line, "#EXT-X-I-FRAME-STREAM-INF:"), strings.HasPrefix(line, "#EXT-X-MEDIA:"):
			master = true
		case strings.HasPrefix(line, "#EXT-X-MEDIA-SEQUENCE:"):
			v, err := strconv.ParseUint(strings.TrimPrefix(line, "#EXT-X-MEDIA-SEQUENCE:"), 10, 64)
			s.Sequence, s.DurationOK = v, s.DurationOK && err == nil
		case strings.HasPrefix(line, "#EXTINF:"):
			raw, _, comma := strings.Cut(strings.TrimPrefix(line, "#EXTINF:"), ",")
			n, err := strconv.ParseFloat(raw, 64)
			s.DurationOK = s.DurationOK && !pending && comma && err == nil && n >= 0 && n <= 86400
			total += n
			pending = true
		case line == "#EXT-X-ENDLIST":
			s.EndList = true
		case strings.HasPrefix(line, "#EXT-X-BYTERANGE:"):
			s.ByteRanges++
		case line == "#EXT-X-DISCONTINUITY":
			if s.Discontinuities == 0 && s.DurationOK && !pending && total >= 0 && total < 1e9 {
				s.FirstDiscontinuityMS = int64(math.Round(total * 1000))
			}
			s.Discontinuities++
		case line != "" && !strings.HasPrefix(line, "#"):
			s.Segments++
			s.DurationOK, pending = s.DurationOK && pending, false
			ref, _, _ := strings.Cut(line, "?")
			kind := hlsTrackClass(ref)
			if s.Segments == 1 {
				s.Track = kind
			} else if s.Track != kind {
				s.Track = "unknown-or-muxed"
			}
		}
	}
	if master {
		return hlsPlaylistExtent{}
	}
	s.DurationOK = s.DurationOK && !pending && s.Segments > 0 && total > 0 && total < 1e9
	if s.DurationOK {
		s.DurationMS = int64(math.Round(total * 1000))
	}
	return s
}
