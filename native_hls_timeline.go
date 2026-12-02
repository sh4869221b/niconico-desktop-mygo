package main

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"path"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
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

type hlsRequestTrace struct {
	Ordinal          uint64        `json:"ordinal"`
	Track            string        `json:"track"`
	Method           string        `json:"method"`
	RequestedRange   hlsByteRange  `json:"requested_range"`
	ForwardedRange   hlsByteRange  `json:"forwarded_range"`
	ReturnedRange    *hlsByteRange `json:"upstream_range,omitempty"`
	UpstreamStatus   int           `json:"upstream_status,omitempty"`
	DownstreamStatus int           `json:"downstream_status,omitempty"`
	ContentLength    *int64        `json:"upstream_length,omitempty"`
	BytesRead        int64         `json:"body_bytes_read"`
	BytesWritten     int64         `json:"body_bytes_written"`
	StartedNS        int64         `json:"start_ns"`
	HeadersNS        *int64        `json:"headers_ns,omitempty"`
	FinishedNS       *int64        `json:"finish_ns,omitempty"`
	CanceledNS       *int64        `json:"cancel_observed_ns,omitempty"`
	ReadErrorNS      *int64        `json:"read_error_ns,omitempty"`
	WriteErrorNS     *int64        `json:"write_error_ns,omitempty"`
	ShortCopyNS      *int64        `json:"short_copy_observed_ns,omitempty"`
	ReadError        string        `json:"read_error_class,omitempty"`
	WriteError       string        `json:"write_error_class,omitempty"`
	Failure          string        `json:"request_failure,omitempty"`
	PlaylistID       int           `json:"playlist_id,omitempty"`
	SegmentOrdinal   *uint64       `json:"segment_ordinal,omitempty"`
	SegmentComplete  bool          `json:"segment_response_complete,omitempty"`
}

type hlsRequestObservation struct {
	trace    hlsRequestTrace
	owner    *hlsTerminalEvidence
	ctx      context.Context
	cancel   atomic.Pointer[int64]
	stop     func() bool
	coverage hlsCoverageMatch
	fmp4     *hlsFMP4Response
}

func (e *hlsTerminalEvidence) stamp() int64 {
	if e.origin.IsZero() {
		return 0
	}
	return time.Since(e.origin).Nanoseconds()
}

func (e *hlsTerminalEvidence) begin(r *http.Request, track, forwardedRange, token string) *hlsRequestObservation {
	e.mu.Lock()
	if e.stopped {
		e.mu.Unlock()
		return nil
	}
	e.data.Requests++
	t := hlsRequestTrace{Ordinal: e.data.Requests, Track: track, Method: r.Method, StartedNS: e.stamp(),
		RequestedRange: hlsRequestedRange(r.Header.Get("Range")), ForwardedRange: hlsRequestedRange(forwardedRange)}
	match := e.matchCoverage(r.Method, token, t.ForwardedRange)
	if match.playlist != nil {
		t.PlaylistID = match.playlist.id
		t.SegmentOrdinal = new(match.playlist.extent.Sequence + uint64(match.index))
		t.Track = match.playlist.extent.Track
	}
	e.data.InFlight++
	if len(e.active) < hlsTimelineLimit {
		e.active = append(e.active, t)
	} else {
		e.data.ActiveOverflow = true
	}
	e.mu.Unlock()
	o := &hlsRequestObservation{trace: t, owner: e, ctx: r.Context(), coverage: match}
	o.stop = context.AfterFunc(o.ctx, o.observeCancel)
	return o
}

func (o *hlsRequestObservation) observeCancel() {
	at := new(o.owner.stamp())
	for {
		old := o.cancel.Load()
		if old != nil && *old <= *at || o.cancel.CompareAndSwap(old, at) {
			return
		}
	}
}

func (o *hlsRequestObservation) headers(res *http.Response) {
	o.trace.HeadersNS = new(o.owner.stamp())
	o.trace.UpstreamStatus = res.StatusCode
	o.trace.ReturnedRange = new(hlsReturnedRange(res.Header.Get("Content-Range")))
	if res.ContentLength >= 0 {
		o.trace.ContentLength = new(res.ContentLength)
	}
}

func (o *hlsRequestObservation) finish() {
	o.stop()
	if o.ctx.Err() != nil {
		o.observeCancel()
	}
	t := o.trace
	t.FinishedNS, t.CanceledNS = new(o.owner.stamp()), o.cancel.Load()
	e := o.owner
	e.mu.Lock()
	defer e.mu.Unlock()
	e.data.InFlight--
	for i, active := range e.active {
		if active.Ordinal == t.Ordinal {
			e.active = append(e.active[:i], e.active[i+1:]...)
			break
		}
	}
	if t.CanceledNS != nil {
		e.data.Canceled++
	}
	if o.coverage.playlist != nil {
		recordCoverage(o.coverage, &t)
	}
	o.finishFMP4(&t)
	if t.CanceledNS != nil || t.ReadErrorNS != nil || t.WriteErrorNS != nil || t.ShortCopyNS != nil || t.Failure != "" {
		if len(e.data.Anomalies) < hlsTimelineLimit {
			e.data.Anomalies = append(e.data.Anomalies, t)
		} else {
			e.data.AnomalyOverflow = true
		}
	} else {
		if len(e.data.Recent) == hlsTimelineLimit {
			copy(e.data.Recent, e.data.Recent[1:])
			e.data.Recent = e.data.Recent[:hlsTimelineLimit-1]
		}
		e.data.Recent = append(e.data.Recent, t)
	}
	e.finishIfDrained()
}

func (e *hlsTerminalEvidence) observeStop() {
	if e != nil {
		at := e.stamp()
		e.update(func(s *hlsTerminalSnapshot) { s.StopObservedNS = &at })
	}
}

func (e *hlsTerminalEvidence) serverStopped() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.stopped = true
	e.finishIfDrained()
}

// Only the application after its event loop has returned waits for the
// handler tail. An unfinished request stays explicitly in flight.
func (e *hlsTerminalEvidence) finalSnapshot() *hlsTerminalSnapshot {
	if e.drained != nil {
		deadline := time.NewTimer(750 * time.Millisecond)
		select {
		case <-e.drained:
		case <-deadline.C:
		}
		deadline.Stop()
	}
	return e.snapshot()
}

func (e *hlsTerminalEvidence) finishIfDrained() {
	if e.stopped && e.data.InFlight == 0 && !e.data.Drained {
		e.data.Drained = true
		if e.drained != nil {
			close(e.drained)
		}
	}
}

func hlsIOErrorClass(err error) string {
	var netErr net.Error
	switch {
	case errors.Is(err, context.Canceled):
		return "canceled"
	case errors.Is(err, io.ErrUnexpectedEOF):
		return "unexpected-eof"
	case errors.Is(err, io.ErrShortWrite):
		return "short-write"
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &netErr) && netErr.Timeout():
		return "timeout"
	default:
		return "io-error"
	}
}

type hlsObservedReader struct {
	io.Reader
	request *hlsRequestObservation
}

func (r hlsObservedReader) Read(p []byte) (int, error) {
	n, err := r.Reader.Read(p)
	t := &r.request.trace
	t.BytesRead += int64(n)
	if n > 0 && r.request.fmp4 != nil {
		r.request.fmp4.parser.read(p[:n])
	}
	if err != nil && err != io.EOF && t.ReadErrorNS == nil {
		t.ReadErrorNS, t.ReadError = new(r.request.owner.stamp()), hlsIOErrorClass(err)
	}
	return n, err
}

type hlsObservedWriter struct {
	io.Writer
	request *hlsRequestObservation
}

func (w hlsObservedWriter) Write(p []byte) (int, error) {
	n, err := w.Writer.Write(p)
	t := &w.request.trace
	t.BytesWritten += int64(n)
	if t.WriteErrorNS == nil && (err != nil || n != len(p)) {
		recordedErr := err
		if recordedErr == nil {
			recordedErr = io.ErrShortWrite
		}
		t.WriteErrorNS, t.WriteError = new(w.request.owner.stamp()), hlsIOErrorClass(recordedErr)
	}
	return n, err
}

func sortHLSRequests(r []hlsRequestTrace) {
	sort.Slice(r, func(i, j int) bool { return r[i].Ordinal < r[j].Ordinal })
}
