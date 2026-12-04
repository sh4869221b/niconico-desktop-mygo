//go:build mygo_danmaku_prewarm

package main

import (
	"bytes"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestDanmakuPrewarmParity(t *testing.T) {
	old := danmakuPrewarmEnabled
	t.Cleanup(func() { danmakuPrewarmEnabled = old })
	cues := benchmarkCues(true, true)
	var a, b danmakuOverlay
	r := ui.Rect{W: 320, H: 180}
	var ms int64
	scale := float32(1)
	x := ui.NewTester(func(c *ui.Context) { a.draw(c, r, cues, ms) }, 450, 300)
	y := ui.NewTester(func(c *ui.Context) { b.draw(c, r, cues, ms) }, 450, 300)
	for _, ts := range []int64{0, 16, 32, 50, 66, 83, 100, 150, 200, 800, 3000, 100, 125, 150, 200, 225, 250} {
		ms = ts
		invalidated := false
		if ts == 800 {
			r.W = 380
			invalidated = true
		}
		if ts == 3000 {
			scale = 1.5
			invalidated = true
			x.SetScale(scale)
			y.SetScale(1.5)
		}
		if ts == 200 && r.W == 380 {
			cues = cues[20:]
			a.cuesChanged = true
			b.cuesChanged = true
			invalidated = true
		}
		danmakuPrewarmEnabled = false
		x.Frame()
		danmakuPrewarmEnabled = true
		y.Frame()
		if !reflect.DeepEqual(a.active, b.active) || !bytes.Equal(x.Image().Pix, y.Image().Pix) {
			t.Fatalf("difference at %d ms", ms)
		}
		if invalidated && len(b.prewarm.values) != 0 {
			t.Fatalf("prepared values survived invalidation at %d ms", ms)
		}
		b.prewarm.scale = scale
		b.prewarmUpcoming(cues, ms, time.Time{}.Add(time.Second), func() time.Time { return time.Time{} }, b.measureUncached)
	}
}

func TestDanmakuPrewarmBounds(t *testing.T) {
	cues := benchmarkCues(false, true)
	var d danmakuOverlay
	for i := range cues {
		cues[i].start += 1100
	}
	now := time.Time{}
	calls := 0
	measure := func(danmakuCue, commentMeasureKey) commentMeasure { calls++; return commentMeasure{} }
	d.prewarmUpcoming(cues, 0, now, func() time.Time { return now }, measure)
	if calls != 0 {
		t.Fatal("worked after deadline")
	}
	d.prewarmUpcoming(cues, 0, now.Add(time.Second), func() time.Time { return now }, measure)
	if calls != prewarmCount {
		t.Fatalf("worked on %d cues", calls)
	}
	for range 50 {
		d.prewarmUpcoming(cues, 0, now.Add(time.Second), func() time.Time { return now }, measure)
	}
	if len(d.prewarm.values) != prewarmEntries {
		t.Fatal("unexpected speculative cache size")
	}
	d.prewarm.reset()
	d.next = 200
	d.prewarmUpcoming(cues, 0, now.Add(time.Second), func() time.Time { return now }, measure)
	if len(d.prewarm.values) != 0 {
		t.Fatal("measured outside lookahead")
	}
}

// Includes the first frame and a burst after a short playback lead-in.
// Uniqueness across iterations prevents the shared text system from making
// this workload warm merely because the benchmark has run before.
func BenchmarkDanmakuColdBurst(b *testing.B) {
	for _, enabled := range []bool{false, true} {
		b.Run(fmt.Sprint(enabled), func(b *testing.B) {
			old := danmakuPrewarmEnabled
			danmakuPrewarmEnabled = enabled
			b.Cleanup(func() { danmakuPrewarmEnabled = old })
			burstMax := time.Duration(0)
			firstMax := time.Duration(0)
			for i := 0; i < b.N; i++ {
				b.StopTimer()
				input := make([]timedComment, 64)
				for j := range input {
					input[j] = timedComment{Body: fmt.Sprintf("固有 %t %d %d ", enabled, i, j) + strings.Repeat("長い固定行\n", 6), VposMs: 1000, Commands: []string{"ue", "big"}}
				}
				input[0].VposMs = 0
				cues := makeDanmakuCues(input)
				var d danmakuOverlay
				r := ui.Rect{W: 960, H: 540}
				var ms int64
				rec := ui.NewRecorder(func(c *ui.Context) { d.draw(c, r, cues, ms) }, ui.RecorderOptions{Width: 960, Height: 540})
				b.StartTimer()
				for f := 0; f <= 60; f++ {
					ms = int64(f) * 1000 / 60
					at := time.Now()
					rec.Frame(time.Duration(ms) * time.Millisecond)
					if enabled {
						d.prewarmFrame(r, 1, cues, ms, time.UnixMilli(ms))
					}
					elapsed := time.Since(at)
					if f == 0 {
						firstMax = max(firstMax, elapsed)
					}
					if f == 60 {
						burstMax = max(burstMax, elapsed)
					}
				}
				b.StopTimer()
				rec.Close()
				b.StartTimer()
			}
			b.ReportMetric(float64(firstMax.Microseconds()), "first-max-us")
			b.ReportMetric(float64(burstMax.Microseconds()), "burst-max-us")
		})
	}
}
