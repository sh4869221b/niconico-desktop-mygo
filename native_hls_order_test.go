package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func boundaryPlaylist() string {
	var body strings.Builder
	body.WriteString("#EXTM3U\n#EXT-X-VERSION:7\n#EXT-X-TARGETDURATION:6\n#EXT-X-MEDIA-SEQUENCE:1\n")
	for i := range 240 {
		if i == 106 {
			body.WriteString("#EXT-X-DISCONTINUITY\n")
		}
		fmt.Fprintf(&body, "#EXTINF:6,\n#EXT-X-BYTERANGE:262144@%d\nasset.cmfv?fixture=redacted\n", i*262144)
	}
	body.WriteString("#EXT-X-ENDLIST\n")
	return body.String()
}

type hlsWaitForCancel struct {
	context.Context
	started chan struct{}
}

func (r hlsWaitForCancel) Read([]byte) (int, error) {
	close(r.started)
	<-r.Done()
	return 0, r.Err()
}

func TestHLSBoundary636SeparatesObservedReadFailureFromLaterCancellation(t *testing.T) {
	playlist, _ := url.Parse("https://" + deliveryHost + "/fixture/index.m3u8")
	segment, _ := playlist.Parse("asset.cmfv?fixture=redacted")
	r := &hlsRelay{host: "127.0.0.1:9999", playlist: playlist.String(),
		terminal: &hlsTerminalEvidence{origin: time.Now(), drained: make(chan struct{})}}
	start := make(chan struct{})
	const before = "bytes=27525120-27525135"   // first bytes of the slot at 630 s
	const boundary = "bytes=27787264-27787279" // first bytes of the slot at 636 s
	const after = "bytes=28049408-28049423"
	r.client = &http.Client{Transport: streamTransportFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.Path == playlist.Path {
			return &http.Response{StatusCode: 200, ContentLength: -1, Header: http.Header{},
				Body: io.NopCloser(strings.NewReader(boundaryPlaylist()))}, nil
		}
		requested := req.Header.Get("Range")
		span := strings.TrimPrefix(requested, "bytes=")
		response := &http.Response{StatusCode: 206, ContentLength: 16,
			Header: http.Header{"Content-Range": {"bytes " + span + "/62914560"}, "Content-Length": {"16"}}}
		switch requested {
		case before:
			response.Body = io.NopCloser(strings.NewReader("0123456789abcdef"))
		case boundary:
			response.Body = io.NopCloser(io.MultiReader(strings.NewReader("0123"), hlsBrokenRead{}))
		case after:
			response.Body = io.NopCloser(hlsWaitForCancel{req.Context(), start})
		default:
			t.Errorf("unexpected fixture byte range")
			return nil, errors.New("unexpected synthetic request")
		}
		return response, nil
	})}
	pw := httptest.NewRecorder()
	r.ServeHTTP(pw, httptest.NewRequest("GET", r.local(playlist), nil))
	if pw.Code != 200 || !strings.Contains(pw.Body.String(), "#EXT-X-DISCONTINUITY\n#EXTINF:6,\n#EXT-X-BYTERANGE:262144@27787264") ||
		!strings.Contains(pw.Body.String(), r.local(segment)) {
		t.Fatal("rewriter changed the synthetic period or byte ranges")
	}
	serve := func(ctx context.Context, header string) {
		req := httptest.NewRequest("GET", r.local(segment), nil).WithContext(ctx)
		req.Header.Set("Range", header)
		r.ServeHTTP(httptest.NewRecorder(), req)
	}
	serve(t.Context(), before)
	serve(t.Context(), boundary)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	done := make(chan struct{})
	go func() { defer close(done); serve(ctx, after) }()
	select {
	case <-start:
	case <-ctx.Done():
		t.Fatal("synthetic range did not reach the intended handler")
	}
	// A synthetic marker on the same clock. This test never runs libmpv.
	eofObserved := r.terminal.stamp()
	beforeShutdown := r.terminal.snapshot()
	r.terminal.observeStop()
	cancel()
	<-done
	r.terminal.serverStopped()
	tail := r.terminal.finalSnapshot()
	if len(beforeShutdown.Playlists) != 1 || beforeShutdown.Playlists[0].FirstDiscontinuityMS != 636000 ||
		beforeShutdown.Playlists[0].DurationMS != 1440000 || beforeShutdown.Playlists[0].ByteRanges != 240 ||
		len(beforeShutdown.Active) != 1 || len(beforeShutdown.Anomalies) != 1 || !tail.Drained || len(tail.Anomalies) != 2 {
		t.Fatalf("wrong fixture extent or request boundaries: %+v / %+v", beforeShutdown, tail)
	}
	first, last := tail.Anomalies[0], tail.Anomalies[1]
	coverage := tail.Coverage[0]
	if coverage.Track != "video" || coverage.Listed != 240 || coverage.MatchedAttempts != 0 ||
		tail.CoverageUnmapped != 3 {
		t.Fatalf("partial subranges cannot establish a declared segment transfer: %+v", coverage)
	}
	if first.Ordinal == last.Ordinal || first.Track != "video" || first.UpstreamStatus != 206 ||
		*first.RequestedRange.First != 27787264 || *first.ReturnedRange.Last != 27787279 ||
		first.ReadErrorNS == nil || *first.ReadErrorNS >= eofObserved || first.CanceledNS != nil ||
		first.BytesRead != 4 || first.BytesWritten != 4 ||
		tail.StopObservedNS == nil || *tail.StopObservedNS < eofObserved ||
		last.CanceledNS == nil || *last.CanceledNS < *tail.StopObservedNS || last.ReadError != "canceled" {
		t.Fatalf("failed to distinguish read failure from later cancellation: %+v / %+v", first, last)
	}
	data, err := json.Marshal(tail)
	if err != nil || strings.Contains(string(data), "fixture") || strings.Contains(string(data), "redacted") ||
		strings.Contains(string(data), "http:") || strings.Contains(string(data), "https:") {
		t.Fatal("receipt contained raw input or failed to encode")
	}
}

func TestHLSTimelineKeepsAnomaliesApartFromBoundedRequestTail(t *testing.T) {
	e := &hlsTerminalEvidence{origin: time.Now()}
	req := httptest.NewRequest("GET", "http://127.0.0.1/fixture", nil)
	req.Header.Set("Range", "bytes=0-1,4-6")
	for i := range 3 * hlsTimelineLimit {
		o := e.begin(req, "unknown-or-muxed", "", "")
		if i == 0 {
			o.trace.Failure = "synthetic"
			o.headers(&http.Response{StatusCode: 416, ContentLength: 0,
				Header: http.Header{"Content-Range": {"bytes */20"}}})
		}
		o.finish()
	}
	s := e.snapshot()
	if s.Requests != 3*hlsTimelineLimit || len(s.Recent) != hlsTimelineLimit || len(s.Anomalies) != 1 ||
		s.Anomalies[0].Ordinal != 1 || s.Recent[0].Ordinal != 2*hlsTimelineLimit+1 ||
		s.Anomalies[0].RequestedRange.Kind != "unsupported" ||
		s.Anomalies[0].ReturnedRange.Kind != "unsatisfied" || *s.Anomalies[0].ReturnedRange.Total != 20 {
		t.Fatalf("bounded evidence lost or preserved unsupported range: %+v", s)
	}
}

type hlsBrokenRead struct{}

func (hlsBrokenRead) Read([]byte) (int, error) { return 0, io.ErrUnexpectedEOF }

func TestHLSInterruptedUnknownLengthCannotLookComplete(t *testing.T) {
	body := strings.Repeat("synthetic", 8192)
	target, _ := url.Parse("https://" + deliveryHost + "/fixture/segment.cmfv")
	for _, capture := range []bool{false, true} {
		relay := &hlsRelay{}
		if capture {
			relay.terminal = &hlsTerminalEvidence{origin: time.Now()}
		}
		relay.client = &http.Client{Transport: streamTransportFunc(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: http.StatusOK, Header: http.Header{},
				ContentLength: -1, Body: io.NopCloser(io.MultiReader(strings.NewReader(body), hlsBrokenRead{}))}, nil
		})}
		server := httptest.NewServer(relay)
		relay.host = strings.TrimPrefix(server.URL, "http://")
		client := server.Client()
		client.Timeout = 5 * time.Second
		res, err := client.Get(relay.local(target))
		if err != nil {
			server.Close()
			t.Fatal(err)
		}
		got, err := io.ReadAll(res.Body)
		res.Body.Close()
		server.Close()
		if len(got) == 0 || !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Fatalf("capture=%t: interrupted body looked complete, bytes=%d, read error=%v", capture, len(got), err)
		}
		if capture {
			s := relay.terminal.snapshot()
			if len(s.Anomalies) != 1 || s.Anomalies[0].ReadError != "unexpected-eof" || s.Anomalies[0].ReadErrorNS == nil ||
				s.Anomalies[0].BytesRead != int64(len(body)) || s.Anomalies[0].ContentLength != nil {
				t.Fatalf("upstream abnormal read evidence: %+v", s)
			}
		}
	}
}
