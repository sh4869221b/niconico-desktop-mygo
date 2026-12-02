package main

import (
	"math"
	"path"
	"strconv"
	"strings"
	"sync"
)

type hlsPlaylistExtent struct {
	Track      string `json:"track"`
	Segments   int    `json:"segments"`
	Sequence   uint64 `json:"media_sequence"`
	EndList    bool   `json:"endlist"`
	DurationOK bool   `json:"duration_valid"`
	DurationMS int64  `json:"extinf_total_ms"`
}

type hlsTerminalSnapshot struct {
	Playlists          []hlsPlaylistExtent `json:"distinct_media_playlists"`
	PlaylistOverflow   bool                `json:"media_playlist_overflow"`
	InFlight           int                 `json:"requests_in_flight"`
	TransportFailures  int                 `json:"upstream_transport_failures"`
	RejectedResponses  int                 `json:"upstream_rejected_responses"`
	LastRejectedStatus int                 `json:"last_upstream_rejected_status"`
	PlaylistFailures   int                 `json:"playlist_read_rewrite_or_write_failures"`
	MediaCopyFailures  int                 `json:"media_copy_failures"`
	Canceled           int                 `json:"canceled_requests"`
}

type hlsTerminalEvidence struct {
	mu   sync.Mutex
	data hlsTerminalSnapshot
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
	s.Playlists = append([]hlsPlaylistExtent{}, s.Playlists...)
	return &s
}

func (e *hlsTerminalEvidence) playlist(body string) {
	extent := summarizeHLSMedia(body)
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
		case line != "" && !strings.HasPrefix(line, "#"):
			s.Segments++
			s.DurationOK, pending = s.DurationOK && pending, false
			ref, _, _ := strings.Cut(line, "?")
			kind := "unknown-or-muxed"
			switch strings.ToLower(path.Ext(ref)) {
			case ".cmfv":
				kind = "video"
			case ".cmfa", ".aac":
				kind = "audio"
			}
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
