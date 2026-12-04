//go:build mygo_comment_budget

package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"runtime"
	"runtime/metrics"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sh4869221b/niconico-desktop-mygo/internal/commenttext"
)

type auditCommentCase struct {
	name   string
	rows   int
	target int
	mixed  bool
}

var auditCommentCases = []auditCommentCase{
	{name: "1000", rows: 1000},
	{name: "15000", rows: 15000},
	{name: "30000", rows: 30000},
	{name: "10000-below", rows: 10000, target: (3 << 19) - 256},
	{name: "10000-above", rows: 10000, target: (3 << 19) + 256},
	{name: "mixed-28000", rows: 28000, mixed: true},
	{name: "mixed-30000", rows: 30000, mixed: true},
	{name: "mixed-32000", rows: 32000, mixed: true},
}

func (a auditCommentCase) body() string {
	if a.mixed {
		// Three synthetic threads, about 24 minutes, with public and scoped
		// author forms, list/overlay formatting, posting fields and commands.
		var buf strings.Builder
		buf.Grow(a.rows * 210)
		buf.WriteString(`{"meta":{"status":200},"data":{"globalComments":[],"threads":[`)
		forks := []string{"main", "easy", "owner"}
		for thread, fork := range forks {
			if thread != 0 {
				buf.WriteByte(',')
			}
			fmt.Fprintf(&buf, `{"id":"thread-%d","fork":"%s","comments":[`, thread, fork)
			first, end := thread*a.rows/3, (thread+1)*a.rows/3
			for i := first; i < end; i++ {
				if i != first {
					buf.WriteByte(',')
				}
				commands := `[]`
				author := fmt.Sprint(1000 + i%891)
				switch i % 9 {
				case 0:
					commands = `["184","red"]`
					author = fmt.Sprintf("nvc:synthetic_user_%d", i%891)
				case 1:
					commands = `["ue","small"]`
				case 2:
					commands = `["shita"]`
				}
				body := " 再生テスト"
				if i%31 == 0 {
					body = ` A\nB 「合成テスト」`
				}
				fmt.Fprintf(&buf, `{"no":%d,"vposMs":%d,"body":"synthetic-%d%s","commands":%s,"userId":"%s","postedAt":"2024-01-01T00:00:00Z","isMyPost":false,"score":0,"nicoruCount":1}`, i+1, i*48, i, body, commands, author)
			}
			buf.WriteString(`]}`)
		}
		buf.WriteString(`]}}`)
		return buf.String()
	}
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
	if len(body) > 8<<20 {
		t.Fatalf("fixture exceeds the existing request bound: %d", len(body))
	}
	calls := installAuditCommentTransport(t, body)
	stream, err := testNativePlaybackStream()
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	stream.Pause()
	stream.Seek(100 * time.Millisecond)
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
	var callbackReady atomic.Bool
	b := &browser{player: p, nativeDisplay: nativeDisplayPreferences{Danmaku: "show"},
		dispatchCatalog: func(fn func()) {
			at := time.Now()
			callbackReady.Store(true)
			pending <- queuedResult{fn: fn, at: at}
		}}
	// Warm the identical clipboard-free player scene before it requests
	// comments. Both surfaces and follow are fixed, with an empty NG list.
	n.displayPending = false
	draw := func(c *ui.Context) { b.drawPlayer(p, c) }
	var paint func(time.Duration) bool
	var tester *ui.Tester
	if fixture.mixed || fixture.target > 0 || fixture.rows == 1000 {
		// This host rasterizes the real player view and keeps its visible
		// text and pixels. Neither host calls DXGI or opens a real service.
		tester = ui.NewTesterWith(draw, 960, 560, ui.TesterOptions{Now: time.Unix(946684800, 0)})
		paint = func(time.Duration) bool {
			tester.Frame()
			return tester.HasText("synthetic-") && len(tester.Image().Pix) != 0
		}
	} else {
		rec := ui.NewRecorder(draw, ui.RecorderOptions{Width: 960, Height: 560, Scale: 1, FrameRate: 60})
		defer rec.Close()
		rec.Frame(0)
		paint = func(at time.Duration) bool {
			scene := rec.Frame(at)
			return scene != nil && len(scene.Glyphs) != 0
		}
	}
	runtime.GC()
	memory := []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}}
	base := sampleAuditMemory(memory)
	if runtime.GOOS == "windows" && base.workingSet == 0 {
		t.Fatal("could not measure Windows process working set")
	}
	started := make(chan struct{})
	done := make(chan struct{})
	type peaks struct{ all, preparation auditMemory }
	peak := make(chan peaks, 1)
	go func() {
		samples := []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}}
		tick := time.NewTicker(time.Millisecond)
		defer tick.Stop()
		best := peaks{all: base, preparation: base}
		record := func() {
			got := sampleAuditMemory(samples)
			best.all.heap = max(best.all.heap, got.heap)
			best.all.workingSet = max(best.all.workingSet, got.workingSet)
			if !callbackReady.Load() {
				best.preparation.heap = max(best.preparation.heap, got.heap)
				best.preparation.workingSet = max(best.preparation.workingSet, got.workingSet)
			}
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
	stopSampling := sync.OnceFunc(func() {
		close(done)
		maximum := <-peak
		t.Logf("audit-memory rows=%d bytes=%d heap-base=%d heap-peak=%d ws-base=%d ws-peak=%d prep-heap=%d prep-ws=%d",
			fixture.rows, len(body), base.heap, maximum.all.heap, base.workingSet, maximum.all.workingSet, maximum.preparation.heap, maximum.preparation.workingSet)
	})
	defer stopSampling()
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
		hasContent := paint(time.Duration(i) * cadence)
		now := time.Now()
		gaps = append(gaps, now.Sub(last))
		last = now
		if firstVisible == 0 && hasContent && len(n.danmaku.active) != 0 && len(n.commentRows) != 0 {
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

	stopSampling()
	if fixture.mixed || fixture.target > 0 || fixture.rows == 1000 {
		sum := sha256.New()
		for _, c := range n.allComments {
			fmt.Fprintf(sum, "%d|%s|%q|%s|%s\n", c.VposMs, c.Body, c.Commands, c.author.ID, c.author.Video)
		}
		for _, cue := range n.comments {
			io.WriteString(sum, cue.body)
			fmt.Fprintln(sum, cue.start, cue.end, cue.style, cue.author)
		}
		auditPairedRaster(t, body, n.allComments, n.commentNotice)
		t.Logf("audit-parity rows=%d state=%x pixel-match=true", len(n.allComments), sum.Sum(nil))
	}
	sort.Slice(gaps, func(i, j int) bool { return gaps[i] < gaps[j] })
	t.Logf("audit-display rows=%d bytes=%d retained=%d requests=%d response-cues-us=%d result-ui-us=%d first-scene-us=%d scene-ci-p95-us=%d scene-ci-max-us=%d frames=%d",
		fixture.rows, len(body), len(n.commentRows), calls(), ready.Microseconds(), install.Microseconds(), firstVisible.Microseconds(), gaps[(95*len(gaps)+99)/100-1].Microseconds(),
		gaps[len(gaps)-1].Microseconds(), len(gaps))
}

// Compare the two outputs in one renderer and font environment, with a blank
// frame between them, after latency and memory sampling has stopped. Distinct
// Windows processes can choose different raster pixels for the same scene.
func auditPairedRaster(t *testing.T, body string, got []timedComment, notice string) {
	t.Helper()
	var ref struct {
		Data struct {
			Threads []struct{ Comments []timedComment }
		}
	}
	if err := json.Unmarshal([]byte(body), &ref); err != nil {
		t.Fatal(err)
	}
	var want []timedComment
	for _, thread := range ref.Data.Threads {
		for _, row := range thread.Comments {
			if row.VposMs < 0 || row.VposMs > 86_400_000 || len(want) >= 15000 {
				continue
			}
			row.Body = commenttext.List(row.Body)
			if row.Body == "" {
				continue
			}
			row.author = authorForComment("sm9", row.UserID, row.Commands)
			row.UserID = nil
			want = append(want, row)
		}
	}
	slices.SortStableFunc(want, func(a, b timedComment) int { return int(a.VposMs - b.VposMs) })
	if !reflect.DeepEqual(want, got) {
		t.Fatal("decoded rows differ from bulk reference")
	}
	var b browser
	view := ui.NewTesterWith(func(c *ui.Context) {
		if b.player != nil {
			b.drawPlayer(b.player, c)
		}
	}, 960, 560, ui.TesterOptions{Now: time.Unix(946684800, 0)})
	pixels := func(rows []timedComment) []byte {
		stream, e := testNativePlaybackStream()
		if e != nil {
			t.Fatal(e)
		}
		defer stream.Close()
		stream.Pause()
		stream.Seek(100 * time.Millisecond)
		route := routeFor(home + "watch/sm9")
		n := newNativeAttempt(route, 0, false, func() {})
		n.recorded, n.loadingStream, n.displayPending = true, false, false
		n.stream = stream
		n.stagedComments = &nativeCommentData{rows: rows, cues: makeDanmakuCues(rows), notice: notice}
		b.player = &playerWindow{native: n, target: route.target}
		view.Frame()
		if !view.HasText("synthetic-") || len(n.danmaku.active) == 0 || len(n.commentRows) != len(rows) {
			t.Fatal("comparison surfaces were not populated")
		}
		pix := bytes.Clone(view.Image().Pix)
		b.player = nil
		view.Frame()
		return pix
	}
	if !bytes.Equal(pixels(want), pixels(got)) {
		t.Fatal("bulk and tested rows paint different pixels in the same renderer")
	}
}
