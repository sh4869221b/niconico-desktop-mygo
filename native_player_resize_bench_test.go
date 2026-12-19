package main

import (
	"fmt"
	"image"
	"slices"
	"testing"
	"time"

	"github.com/sh4869221b/niconico-mygo-shared/mygo/ui"
)

// Exercise the real player layout, comment list and software renderer while
// paused at a fixed timestamp. Each sample ends after the new viewport is drawn.
func BenchmarkNativePlayerHorizontalResize(b *testing.B) {
	for _, step := range []int{600, 25} {
		b.Run(fmt.Sprintf("cue-every-%d-ms", step), func(b *testing.B) {
			s, err := ui.NewVideoPlayer(danmakuTestVideo{image.NewRGBA(image.Rect(0, 0, 40, 30))})
			if err != nil {
				b.Fatal(err)
			}
			defer s.Close()
			n := &nativePlayer{stream: s, recorded: true, showComments: true, startAt: 6 * time.Second}
			for ms := 0; ms < 18_000; ms += step {
				i := ms / step
				line := timedComment{Body: fmt.Sprintf("移動コメント %04d テスト", i), VposMs: int64(ms)}
				if i%11 == 0 {
					line.Commands = []string{"ue", "big"}
					line.Body += "\n固定の複数行"
				}
				n.allComments = append(n.allComments, line)
			}
			n.allCues = makeDanmakuCues(n.allComments)
			n.applyCommentNG(nil)
			p := &playerWindow{native: n}
			app := &browser{}
			v := ui.NewTester(func(c *ui.Context) { app.drawPlayer(p, c) }, 930, 640)
			if err := v.Click("一時停止"); err != nil {
				b.Fatal(err)
			}
			s.Seek(6 * time.Second)
			v.Frame()
			v.SetSize(1015, 640)
			v.Frame()
			wide, h := n.danmaku.Width, n.danmaku.Height
			v.SetSize(930, 640)
			v.Frame()
			narrow := n.danmaku.Width
			visible := 0
			for _, cue := range n.allCues {
				if cue.Start <= 6000 && 6000 < cue.End {
					visible++
				}
			}
			if narrow >= wide || h != n.danmaku.Height || visible == 0 || len(n.danmaku.Active) != visible || len(n.commentRows) != len(n.allComments) {
				b.Fatalf("invalid setup %v,%v,%v,%v; active %d rows %d", narrow, wide, h, n.danmaku.Height, len(n.danmaku.Active), len(n.commentRows))
			}
			times := make([]time.Duration, 0, b.N)
			var i int
			b.ReportAllocs()
			for b.Loop() {
				w, expectedWidth := 1015, wide
				if i%2 == 1 {
					w, expectedWidth = 930, narrow
				}
				start := time.Now()
				v.SetSize(w, 640)
				v.Frame()
				times = append(times, time.Since(start))
				if n.danmaku.Width != expectedWidth || n.danmaku.Height != h || len(n.danmaku.Active) != visible {
					b.Fatal("lost geometry")
				}
				i++
			}
			slices.Sort(times)
			b.ReportMetric(float64(times[len(times)/2])/1e6, "median-ms")
			b.ReportMetric(float64(len(n.danmaku.Active)), "active")
			b.ReportMetric(float64(narrow), "narrow-DIP")
			b.ReportMetric(float64(wide), "wide-DIP")
			b.ReportMetric(float64(h), "height-DIP")
		})
	}
}
