package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHLSCoverageDistinguishesRepeatedAndUnverifiedResponses(t *testing.T) {
	body := "#EXTM3U\n#EXT-X-MEDIA-SEQUENCE:40\n#EXTINF:2,\n#EXT-X-BYTERANGE:10@0\nfixture-private.cmfv\n" +
		"#EXTINF:2,\n#EXT-X-BYTERANGE:10\nfixture-private.cmfv\n#EXTINF:2,\nother.cmfv\n#EXT-X-ENDLIST\n"
	extent := summarizeHLSMedia(body)
	refs := hlsCoverageRefs(body, extent, func(s string) string { return s })
	if len(refs) != 3 || refs[1].first != 10 || refs[1].last != 19 || refs[2].first != -1 {
		t.Fatalf("incorrect implicit offset: %+v", refs)
	}

	e := &hlsTerminalEvidence{}
	for range 2 { // Re-reading the same playlist doesn't allocate a new ID.
		e.registerCoverage("playlist-private", extent, refs, nil)
	}
	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1", nil)
	attempt := func(token, requested, returned string, status int, length int64) {
		o := e.begin(req, "unknown-or-muxed", requested, token)
		o.headers(&http.Response{StatusCode: status, ContentLength: length, Header: http.Header{"Content-Range": {returned}}})
		o.trace.BytesRead, o.trace.BytesWritten = length, length
		o.finish()
	}
	attempt(refs[0].token, "bytes=0-9", "bytes 0-9/20", 206, 10)
	attempt(refs[0].token, "bytes=0-9", "bytes 0-9/20", 206, 10)
	attempt(refs[1].token, "bytes=10-", "bytes 10-18/20", 206, 9)
	attempt(refs[2].token, "bytes=2-", "bytes 2-9/10", 206, 8)
	attempt(refs[2].token, "bytes=0-", "bytes 0-9/10", 206, 10)
	attempt(refs[0].token, "bytes=0-", "", 200, 20) // A full resource doesn't prove transfer of a declared range.
	s := e.snapshot()
	if len(s.Coverage) != 1 {
		t.Fatalf("wrong coverage sets: %+v", s.Coverage)
	}
	one := s.Coverage[0]
	if one.Track != "video" || one.Listed != 3 || one.MatchedAttempts != 6 ||
		one.CompleteDistinct != 2 || one.RepeatedComplete != 1 || one.Changed ||
		len(one.MissingIntervals) != 1 || one.MissingIntervals[0] != [2]uint64{41, 41} {
		t.Fatalf("wrong per-ordinal coverage: %+v", one)
	}
	if s.Recent[2].Track != "video" || *s.Recent[2].SegmentOrdinal != 41 || s.Recent[2].SegmentComplete {
		t.Fatalf("partial transfer was misclassified: %+v", s.Recent[2])
	}
	data, err := json.Marshal(s)
	if err != nil || strings.Contains(string(data), "private") || strings.Contains(string(data), ".cmfv") {
		t.Fatal("receipt leaked a URL, route, or internal identifier")
	}
}

func TestHLSCoverageFailsClosedForAmbiguousOrChangedDeclarations(t *testing.T) {
	e := &hlsTerminalEvidence{}
	body := "#EXTM3U\n#EXTINF:2,\nsegment.cmfa\n#EXTINF:2,\nsegment.cmfa\n#EXT-X-ENDLIST\n"
	extent := summarizeHLSMedia(body)
	refs := hlsCoverageRefs(body, extent, func(s string) string { return s })
	e.registerCoverage("playlist", extent, refs, nil)
	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1", nil)
	e.begin(req, "audio", "", refs[0].token).finish()
	changed := append([]hlsSegmentRef{}, refs...)
	changed[1].token = "different"
	e.registerCoverage("playlist", extent, changed, nil)
	e.begin(req, "audio", "", refs[0].token).finish()
	s := e.snapshot()
	if !s.CoverageIncomplete || s.CoverageAmbiguous != 2 || !s.Coverage[0].Changed ||
		s.Coverage[0].MatchedAttempts != 0 || s.Coverage[0].CompleteDistinct != 0 ||
		s.Recent[0].SegmentOrdinal != nil || s.Recent[1].SegmentOrdinal != nil {
		t.Fatalf("ambiguous or changed mapping must remain unproven: %+v", s)
	}
}
