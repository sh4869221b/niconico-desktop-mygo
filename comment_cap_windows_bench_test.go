//go:build mygo_comment_budget

package main

import (
	"context"
	"fmt"
	"net/http"
	"runtime"
	"runtime/metrics"
	"sort"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

type auditCommentCase struct {
	name   string
	rows   int
	target int
}

var auditCommentCases = []auditCommentCase{
	{name: "1000", rows: 1000},
	{name: "15000", rows: 15000},
	{name: "30000", rows: 30000},
	{name: "10000-below", rows: 10000, target: (3 << 19) - 256},
	{name: "10000-above", rows: 10000, target: (3 << 19) + 256},
}

func (a auditCommentCase) body() string {
	build := func(extra int) string {
		var buf strings.Builder
		buf.Grow(max(192+a.rows*62, a.target))
		buf.WriteString(`{"meta":{"status":200},"data":{"threads":[{"comments":[`)
		for i := range a.rows {
			if i > 0 {
				buf.WriteByte(',')
			}
			fmt.Fprintf(&buf, `{"body":"synthetic-%d%s","vposMs":%d,"commands":["red"]}`,
				i, strings.Repeat("x", extra/a.rows+auditBoolToInt(i < extra%a.rows)), i)
		}
		buf.WriteString(`]}]}}`)
		return buf.String()
	}
	body := build(0)
	if a.target > 0 {
		body = build(a.target - len(body))
	}
	return body
}

func auditBoolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func installAuditCommentTransport(t testing.TB, body string) func() int32 {
	t.Helper()
	old := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = old })
	var calls atomic.Int32
	http.DefaultTransport = requestFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "public.nvcomment.nicovideo.jp" || r.URL.Path != "/v1/threads" || r.Method != http.MethodPost {
			return nil, fmt.Errorf("unexpected fixture request")
		}
		calls.Add(1)
		return testResponse(200, body), nil
	})
	return calls.Load
}

func auditCommentWatch() watchData {
	var w watchData
	w.Video.ID = "sm9"
	w.Comment.NVComment.Server = "https://public.nvcomment.nicovideo.jp"
	w.Comment.NVComment.Params = []byte(`{}`)
	w.Comment.NVComment.ThreadKey = "synthetic"
	return w
}

func BenchmarkAuditCommentInput(b *testing.B) {
	for _, fixture := range auditCommentCases {
		b.Run(fixture.name, func(b *testing.B) {
			body := fixture.body()
			installAuditCommentTransport(b, body)
			watch := auditCommentWatch()
			want := min(fixture.rows, 15000)
			tailPrefix := fmt.Sprintf("synthetic-%d", want-1)
			b.ReportAllocs()
			for b.Loop() {
				rows, err := nativeComments(b.Context(), watch)
				if err != nil || len(rows) != want || !strings.HasPrefix(rows[want-1].Body, tailPrefix) {
					b.Fatal("wrong cutoff", err, len(rows))
				}
			}
			b.ReportMetric(float64(len(body)), "in-B")
		})
	}
}

type auditMemory struct{ heap, workingSet uint64 }

func sampleAuditMemory(mem []metrics.Sample) auditMemory {
	metrics.Read(mem)
	return auditMemory{heap: mem[0].Value.Uint64(), workingSet: auditWorkingSet()}
}

func TestAuditCommentDisplay(t *testing.T) {
	for _, f := range auditCommentCases {
		t.Run(f.name, func(t *testing.T) { measureAuditCommentDisplay(t, f) })
	}
}

func measureAuditCommentDisplay(t *testing.T, fixture auditCommentCase) {
	body := fixture.body()
	if fixture.target > 0 && len(body) != fixture.target {
		t.Fatalf("wrong body length: %d instead of %d", len(body), fixture.target)
	}
	calls := installAuditCommentTransport(t, body)
	stream, err := testNativePlaybackStream()
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	stream.Seek(100 * time.Millisecond)
	stream.Pause()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	route := routeFor(home + "watch/sm9")
	n := newNativeAttempt(route, 0, false, cancel)
	n.stream, n.recorded, n.loadingStream = stream, true, false
	n.metadataCtx, n.metadataRoute, n.metadataWatch = ctx, route, auditCommentWatch()
	p := &playerWindow{native: n, target: route.target}
	type queuedResult struct {
		fn func()
		at time.Time
	}
	pending := make(chan queuedResult, 1)
	b := &browser{player: p, nativeDisplay: nativeDisplayPreferences{Danmaku: "show"},
		dispatchCatalog: func(fn func()) { pending <- queuedResult{fn: fn, at: time.Now()} }}
	// Warm the identical clipboard-free player scene before it requests
	// comments. Both surfaces and follow are fixed, with an empty NG list.
	n.displayPending = false
	rec := ui.NewRecorder(func(c *ui.Context) { b.drawPlayer(p, c) },
		ui.RecorderOptions{Width: 960, Height: 560, Scale: 1, FrameRate: 60})
	defer rec.Close()
	rec.Frame(0)
	runtime.GC()
	memory := []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}}
	base := sampleAuditMemory(memory)
	if runtime.GOOS == "windows" && base.workingSet == 0 {
		t.Fatal("could not measure Windows process working set")
	}
	started := make(chan struct{})
	done := make(chan struct{})
	peak := make(chan auditMemory, 1)
	go func() {
		samples := []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}}
		tick := time.NewTicker(time.Millisecond)
		defer tick.Stop()
		best := base
		record := func() {
			got := sampleAuditMemory(samples)
			best.heap = max(best.heap, got.heap)
			best.workingSet = max(best.workingSet, got.workingSet)
		}
		close(started)
		for {
			select {
			case <-tick.C:
				record()
			case <-done:
				record()
				peak <- best
				return
			}
		}
	}()
	<-started
	defer func() {
		close(done)
		maximum := <-peak
		t.Logf("audit-memory rows=%d bytes=%d heap-base=%d heap-peak=%d ws-base=%d ws-peak=%d",
			fixture.rows, len(body), base.heap, maximum.heap, base.workingSet, maximum.workingSet)
	}()
	const cadence = time.Second / 60
	gaps := make([]time.Duration, 0, 30)
	begin := time.Now()
	b.fetchVisibleNativeComments(p, n)
	last := begin
	var ready, install, firstVisible time.Duration
	for i := 1; i <= 30; i++ {
		if remaining := time.Until(begin.Add(time.Duration(i) * cadence)); remaining > 0 {
			time.Sleep(remaining)
		}
		select {
		case result := <-pending:
			ready = result.at.Sub(begin)
			result.fn()
			install = time.Since(begin)
		default:
		}
		scene := rec.Frame(time.Duration(i) * cadence)
		now := time.Now()
		gaps = append(gaps, now.Sub(last))
		last = now
		if firstVisible == 0 && scene != nil && len(n.danmaku.active) != 0 && len(n.commentRows) != 0 {
			firstVisible = now.Sub(begin)
		}
	}
	want := min(fixture.rows, 15000)
	if calls() != 1 || n.commentsFailed || ready <= 0 || install < ready || firstVisible == 0 {
		t.Fatalf("invalid dispatch, requests=%d failure=%v cues=%v dispatch=%v first=%v", calls(), n.commentsFailed, ready, install, firstVisible)
	}
	if len(n.allComments) != want || len(n.comments) != want || len(n.commentRows) != want {
		t.Fatalf("invalid counts, decoded=%d overlay=%d list=%d want=%d", len(n.allComments), len(n.comments), len(n.commentRows), want)
	}
	if !n.showComments || n.hideCommentPanel || n.follow.manual || len(b.commentNG.blocked) != 0 {
		t.Fatalf("invalid display configuration, overlay=%t list=%t follow=%t ng-count=%d", n.showComments, !n.hideCommentPanel, !n.follow.manual, len(b.commentNG.blocked))
	}
	if !strings.HasPrefix(n.allComments[want-1].Body, fmt.Sprintf("synthetic-%d", want-1)) {
		t.Fatal("the last retained fixture comment changed")
	}

	sort.Slice(gaps, func(i, j int) bool { return gaps[i] < gaps[j] })
	t.Logf("audit-display rows=%d bytes=%d retained=%d requests=%d response-cues-us=%d result-ui-us=%d first-scene-us=%d scene-ci-p95-us=%d scene-ci-max-us=%d frames=%d",
		fixture.rows, len(body), len(n.commentRows), calls(), ready.Microseconds(), install.Microseconds(), firstVisible.Microseconds(), gaps[(95*len(gaps)+99)/100-1].Microseconds(),
		gaps[len(gaps)-1].Microseconds(), len(gaps))
}
