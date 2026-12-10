//go:build mygo_experiment_mpv

package main

import (
	"crypto/sha256"
	"encoding/base64"
	"io"
	"math"
	"net/http"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"
)

const hlsTimelineLimit = 24

// Bounds contain numbers only. An unsupported or multipart range carries
// its class but never the original header.
type hlsByteRange struct {
	Kind  string `json:"kind"`
	First *int64 `json:"first,omitempty"`
	Last  *int64 `json:"last,omitempty"`
	Total *int64 `json:"total_or_suffix,omitempty"`
}

func hlsRangeNumber(s string) *int64 {
	n, err := strconv.ParseUint(s, 10, 63)
	if err != nil {
		return nil
	}
	return new(int64(n))
}

func hlsRequestedRange(raw string) hlsByteRange {
	if raw == "" {
		return hlsByteRange{Kind: "absent"}
	}
	value, ok := strings.CutPrefix(raw, "bytes=")
	first, last, dash := strings.Cut(value, "-")
	if !ok || !dash {
		return hlsByteRange{Kind: "unsupported"}
	}
	a, b := hlsRangeNumber(first), hlsRangeNumber(last)
	switch {
	case a != nil && b != nil && *a <= *b:
		return hlsByteRange{Kind: "closed", First: a, Last: b}
	case a != nil && last == "":
		return hlsByteRange{Kind: "open", First: a}
	case first == "" && b != nil:
		return hlsByteRange{Kind: "suffix", Total: b}
	}
	return hlsByteRange{Kind: "unsupported"}
}

func hlsReturnedRange(raw string) hlsByteRange {
	if raw == "" {
		return hlsByteRange{Kind: "absent"}
	}
	value, unit := strings.CutPrefix(raw, "bytes ")
	span, total, slash := strings.Cut(value, "/")
	length := hlsRangeNumber(total)
	if !unit || !slash || (total != "*" && length == nil) {
		return hlsByteRange{Kind: "unsupported"}
	}
	if span == "*" && length != nil {
		return hlsByteRange{Kind: "unsatisfied", Total: length}
	}
	rangeValue := hlsRequestedRange("bytes=" + span)
	if rangeValue.Kind != "closed" || length != nil && *rangeValue.Last >= *length {
		return hlsByteRange{Kind: "unsupported"}
	}
	rangeValue.Total = length
	return rangeValue
}

func hlsTrackClass(uriPath string) string {
	switch strings.ToLower(path.Ext(uriPath)) {
	case ".cmfv":
		return "video"
	case ".cmfa", ".aac":
		return "audio"
	}
	return "unknown-or-muxed"
}

type hlsPlaylistExtent struct {
	Track                string `json:"track"`
	Segments             int    `json:"segments"`
	Sequence             uint64 `json:"media_sequence"`
	KeyTagSeen           bool   `json:"key_tag_seen"`
	EndList              bool   `json:"endlist"`
	DurationOK           bool   `json:"duration_valid"`
	DurationMS           int64  `json:"extinf_total_ms"`
	ByteRanges           int    `json:"byterange_tags,omitempty"`
	Discontinuities      int    `json:"discontinuities,omitempty"`
	FirstDiscontinuityMS int64  `json:"first_discontinuity_declared_ms,omitempty"`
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
		case strings.HasPrefix(line, "#EXT-X-KEY:"):
			s.KeyTagSeen = true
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

type guestRelayView struct {
	WrittenBytes                                                                                      int64
	UnknownLengthGET, ClosedRange, OpenRange, SuffixRange, UnsupportedRange                           uint64
	Requests, InFlight, Cancelled, PartialOrFailed, HTTP4xx, HTTP5xx, RangeRequests, PartialResponses uint64
	LastFinishWallMS                                                                                  int64
	CoverageIncomplete                                                                                bool
	CoverageAmbiguous, CoverageUnmapped                                                               int
	Declarations                                                                                      []hlsPlaylistExtent
	Coverage                                                                                          []hlsPlaylistCoverage
}
type hlsTerminalEvidence struct {
	mu                 sync.Mutex
	origin             time.Time
	data               guestRelayView
	coverage           []*hlsCoveragePlaylist
	coverageByPlaylist map[string]*hlsCoveragePlaylist
	coverageByResource map[string][]hlsCoverageMatch
}

// Playlists are already rewritten by the stock handler. Retain only a digest of
// its first opaque path component. Never decode/retain its signed upstream URL.
func guestResourceID(localPath string) string {
	s, ok := strings.CutPrefix(localPath, "/")
	if !ok {
		return ""
	}
	id, rest, found := strings.Cut(s, "/")
	if !found || len(id) != 43 || rest == "" {
		return ""
	}
	var encoded [32]byte
	n, err := base64.RawURLEncoding.Decode(encoded[:], []byte(id))
	if err != nil || n != 32 {
		return ""
	}
	sum := sha256.Sum256(encoded[:])
	return string(sum[:])
}
func (e *hlsTerminalEvidence) snapshot() guestRelayView {
	e.mu.Lock()
	defer e.mu.Unlock()
	v := e.data
	v.Coverage = e.playlistCoverage()
	for _, p := range e.coverage {
		v.Declarations = append(v.Declarations, p.extent)
	}
	return v
}

type guestReply struct {
	http.ResponseWriter
	owner    *hlsTerminalEvidence
	host, id string
	status   int
	bytes    int64
	failed   bool
}

func (w *guestReply) WriteHeader(status int)    { w.status = status; w.ResponseWriter.WriteHeader(status) }
func (w *guestReply) record(n int64, err error) { w.bytes += n; w.failed = w.failed || err != nil }
func (w *guestReply) Write(b []byte) (int, error) {
	n, err := w.ResponseWriter.Write(b)
	w.record(int64(n), err)
	return n, err
}
func (w *guestReply) ReadFrom(src io.Reader) (int64, error) {
	// Delegate the stock io.Copy to the original writer, with no body-reader tap.
	n, err := io.Copy(w.ResponseWriter, src)
	w.record(n, err)
	return n, err
}
func (w *guestReply) WriteString(body string) (int, error) {
	if w.id != "" && w.Header().Get("Content-Type") == "application/vnd.apple.mpegurl" {
		extent := summarizeHLSMedia(body)
		if extent.Segments > 0 {
			prefix := "http://" + w.host
			refs := hlsCoverageRefs(body, extent, func(line string) string {
				path, ok := strings.CutPrefix(line, prefix)
				if !ok {
					return ""
				}
				return guestResourceID(path)
			})
			w.owner.registerCoverage(w.id, extent, refs)
		}
	}
	n, err := io.WriteString(w.ResponseWriter, body)
	w.record(int64(n), err)
	return n, err
}
func (e *hlsTerminalEvidence) wrap(p *hlsRelay) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, ".key") {
			p.ServeHTTP(w, r)
			return
		}
		id := guestResourceID(r.URL.Path)
		response := guestReply{ResponseWriter: w, owner: e, host: p.host, id: id, status: 200}
		requestRange := hlsRequestedRange(r.Header.Get("Range"))
		e.mu.Lock()
		e.data.Requests++
		e.data.InFlight++
		if requestRange.Kind != "absent" {
			e.data.RangeRequests++
			switch requestRange.Kind {
			case "closed":
				e.data.ClosedRange++
			case "open":
				e.data.OpenRange++
			case "suffix":
				e.data.SuffixRange++
			default:
				e.data.UnsupportedRange++
			}
		}
		match := e.matchCoverage(r.Method, id, requestRange)
		e.mu.Unlock()
		defer func() {
			e.mu.Lock()
			defer e.mu.Unlock()
			e.data.InFlight--
			e.data.LastFinishWallMS = time.Since(e.origin).Milliseconds()
			if response.status >= 400 && response.status < 500 {
				e.data.HTTP4xx++
			}
			if response.status >= 500 {
				e.data.HTTP5xx++
			}
			if response.status == 206 {
				e.data.PartialResponses++
			}
			length := hlsRangeNumber(w.Header().Get("Content-Length"))
			e.data.WrittenBytes += response.bytes
			if length == nil && r.Method == http.MethodGet {
				e.data.UnknownLengthGET++
			}
			failed := response.failed || (r.Method == "GET" && length != nil && response.bytes != *length)
			canceled := r.Context().Err() != nil
			if canceled {
				e.data.Cancelled++
			}
			if failed {
				e.data.PartialOrFailed++
			}
			if match.playlist != nil && !failed && !canceled {
				rg := hlsReturnedRange(w.Header().Get("Content-Range"))
				// Successful forwarding under a known length establishes bytes
				// accepted by this writer only, never decoded samples.
				recordGuestWrite(match, response.status, length, rg, response.bytes)
			}
		}()
		p.ServeHTTP(&response, r)
	})
}
