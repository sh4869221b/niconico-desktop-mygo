package main

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"runtime"
	"runtime/metrics"
	"strings"
	"testing"
	"time"
)

func BenchmarkAuditCommentInput(b *testing.B) {
	for _, num := range []int{1000, 15000, 30000} {
		b.Run(fmt.Sprint(num), func(b *testing.B) {
			var buf bytes.Buffer
			buf.WriteString(`{"meta":{"status":200},"data":{"threads":[{"comments":[`)
			for i := range num {
				if i > 0 {
					buf.WriteByte(',')
				}
				fmt.Fprintf(&buf, `{"body":"synthetic-%d","vposMs":%d,"commands":["red"]}`, i, i)
			}
			buf.WriteString(`]}]}}`)
			body := buf.String()
			w := watchData{}
			w.Video.ID = "sm123"
			w.Comment.NVComment.Server = "https://nvcomment.nicovideo.jp"
			w.Comment.NVComment.Params = []byte(`{}`)
			w.Comment.NVComment.ThreadKey = "fixture"
			old := http.DefaultTransport
			http.DefaultTransport = requestFunc(func(r *http.Request) (*http.Response, error) { return testResponse(200, body), nil })
			defer func() { http.DefaultTransport = old }()
			b.ReportMetric(float64(len(body)), "source-B/op")
			b.ReportAllocs()
			for b.Loop() {
				rows, e := nativeComments(context.Background(), w)
				if e != nil || len(rows) != min(num, 15000) || !strings.HasSuffix(rows[len(rows)-1].Body, fmt.Sprint(min(num, 15000)-1)) {
					b.Fatal("wrong cutoff", e, len(rows))
				}
			}
		})
	}
}

func TestAuditCommentPeak(t *testing.T) {
	var buf bytes.Buffer
	buf.WriteString(`{"meta":{"status":200},"data":{"threads":[{"comments":[`)
	for i := range 30000 {
		if i > 0 {
			buf.WriteByte(',')
		}
		fmt.Fprintf(&buf, `{"body":"synthetic-%d","vposMs":%d,"commands":["red"]}`, i, i)
	}
	buf.WriteString(`]}]}}`)
	body := buf.String()
	w := watchData{}
	w.Video.ID = "sm123"
	w.Comment.NVComment.Server = "https://nvcomment.nicovideo.jp"
	w.Comment.NVComment.Params = []byte(`{}`)
	w.Comment.NVComment.ThreadKey = "fixture"
	old := http.DefaultTransport
	http.DefaultTransport = requestFunc(func(r *http.Request) (*http.Response, error) { return testResponse(200, body), nil })
	defer func() { http.DefaultTransport = old }()
	size := []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}}
	runtime.GC()
	metrics.Read(size)
	base := size[0].Value.Uint64()
	ready, done := make(chan struct{}), make(chan struct{})
	finish := make(chan uint64, 1)
	go func() {
		clock := time.NewTicker(250 * time.Microsecond)
		defer clock.Stop()
		peak := base
		close(ready)
		for {
			select {
			case <-clock.C:
				metrics.Read(size)
				peak = max(peak, size[0].Value.Uint64())
			case <-done:
				metrics.Read(size)
				finish <- max(peak, size[0].Value.Uint64())
				return
			}
		}
	}()
	<-ready
	rows, err := nativeComments(t.Context(), w)
	close(done)
	peak := <-finish
	if err != nil || len(rows) != 15000 {
		t.Fatalf("wrong cutoff: %d %v", len(rows), err)
	}
	t.Logf("sampled peak heap increment %d B for %d incoming bytes", peak-base, len(body))
	runtime.KeepAlive(rows)
}
