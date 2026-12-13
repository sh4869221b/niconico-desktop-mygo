package main

import (
	"fmt"
	"image"
	"net/http"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// A synthetic response in thread order. Positions are sorted inside each
// thread, so the request must merge them before building the overlay.
func commentReplayJSON(count, step, burst int, variety string) string {
	var data strings.Builder
	data.WriteString(`{"meta":{"status":200},"data":{"threads":[`)
	for thread := range 3 {
		if thread > 0 {
			data.WriteByte(',')
		}
		data.WriteString(`{"comments":[`)
		for i := thread; i < count; i += 3 {
			if i != thread {
				data.WriteByte(',')
			}
			ms := max(0, i-max(0, burst-1)) * step
			id := i % 8
			if variety != "Repeated" {
				id = i
			}
			prefix := "弾幕テスト"
			if variety == "CJK" {
				prefix = fmt.Sprintf("漢字%c%c例", 0x4e00+i*2, 0x4e01+i*2)
			}
			cmd := `["white"]`
			end := ""
			switch i % 13 {
			case 0:
				cmd, end = `["ue","big","red"]`, `\n　歌詞`
			case 1:
				cmd = `["shita","black"]`
			case 2:
				cmd = `["small","blue"]`
			case 3:
				cmd = `["big","#ff80aa"]`
			}
			fmt.Fprintf(&data, `{"no":%d,"body":"%s %04d！%s","vposMs":%d,"commands":%s,"userId":"%d","isPremium":false}`, i, prefix, id, end, ms, cmd, i%53+1)
		}
		data.WriteString(`]}`)
	}
	data.WriteString(`]}}`)
	return data.String()
}

func replayCommentRequest(b *testing.B, data string) watchData {
	previous := http.DefaultTransport
	b.Cleanup(func() { http.DefaultTransport = previous })
	http.DefaultTransport = requestFunc(func(*http.Request) (*http.Response, error) { return testResponse(200, data), nil })
	var w watchData
	w.Video.ID = "sm9"
	w.Comment.NVComment.Server = "https://nvcomment.nicovideo.jp"
	w.Comment.NVComment.Params = []byte("{}")
	w.Comment.NVComment.ThreadKey = "fixture"
	return w
}

func BenchmarkCommentRequest(b *testing.B) {
	const step, burst = 10, 112
	w := replayCommentRequest(b, commentReplayJSON(nativeCommentLimit, step, burst, "Unique"))
	b.ReportAllocs()
	for b.Loop() {
		rows, err := nativeComments(b.Context(), w)
		if err != nil || len(rows) != nativeCommentLimit || rows[1].VposMs != 0 || rows[len(rows)-1].VposMs != (nativeCommentLimit-burst)*step {
			b.Fatal("invalid response", err)
		}
	}
}

// Run with -benchtime=1x -count=5. Each operation builds a new player,
// installs the response and records 5s at 60 Hz including the comment list
// and lookahead. The first frame is timed separately. There is no network,
// media startup, CPU raster of the scene, GPU submission or Present.
func BenchmarkNativeCommentReplay(b *testing.B) {
	for _, cfg := range []struct {
		name        string
		step, burst int
	}{
		{"Normal", 200, 0}, {"Opening", 40, 112}, {"Dense", 10, 0},
	} {
		varieties := []string{"Repeated", "Unique"}
		if cfg.name == "Opening" {
			varieties = append(varieties, "CJK")
		}
		for _, label := range varieties {
			b.Run(cfg.name+"/"+label, func(b *testing.B) {
				w := replayCommentRequest(b, commentReplayJSON(1200, cfg.step, cfg.burst, label))
				var first, load time.Duration
				var initial, peak, active, glyphs int
				durations := make([]time.Duration, 0, b.N*300)
				var live int64
				const frames = 300
				b.ReportAllocs()
				b.ResetTimer()
				for range b.N {
					b.StopTimer()
					var before, after runtime.MemStats
					runtime.GC()
					runtime.ReadMemStats(&before)
					stream, err := ui.NewVideoPlayer(danmakuTestVideo{image.NewRGBA(image.Rect(0, 0, 64, 36))})
					if err != nil {
						b.Fatal(err)
					}
					n := &nativePlayer{stream: stream, recorded: true, showComments: true}
					p := &playerWindow{native: n}
					app := &browser{player: p}
					rec := ui.NewRecorder(func(c *ui.Context) { app.drawPlayer(p, c) }, ui.RecorderOptions{Width: 1280, Height: 720})
					b.StartTimer()
					t0 := time.Now()
					rows, err := nativeComments(b.Context(), w)
					if err != nil || len(rows) != 1200 {
						b.Fatal(len(rows), err)
					}
					n.stagedComments = &nativeCommentData{rows: rows, cues: makeDanmakuCues(rows)}
					for i := range rows {
						rows[i].Commands = nil
					}
					t1 := time.Now()
					load += t1.Sub(t0)
					rec.Frame(0)
					first += time.Since(t1)
					initial += len(n.danmaku.active)
					for i := 1; i <= frames; i++ {
						start := time.Now()
						scene := rec.Frame(time.Duration(i) * time.Second / 60)
						durations = append(durations, time.Since(start))
						peak = max(peak, len(n.danmaku.active))
						active += len(n.danmaku.active)
						glyphs += len(scene.Glyphs)
					}
					b.StopTimer()
					if n.danmaku.last < 4980 || len(n.commentRows) != len(rows) || peak == 0 {
						b.Fatal("incomplete playback", n.danmaku.last, peak)
					}
					runtime.GC()
					runtime.ReadMemStats(&after)
					live += int64(after.HeapAlloc) - int64(before.HeapAlloc)
					rec.Close()
					stream.Close()
				}
				slices.Sort(durations)
				b.ReportMetric(float64(load)/1e6/float64(b.N), "load-ms")
				b.ReportMetric(float64(first)/1e6/float64(b.N), "first-ms")
				for _, pct := range []int{50, 95, 99, 100} {
					b.ReportMetric(float64(durations[(len(durations)*pct+99)/100-1])/1e6, fmt.Sprintf("p%d-ms", pct))
				}
				b.ReportMetric(float64(live)/float64(b.N)/(1<<20), "heap-MiB")
				b.ReportMetric(float64(initial)/float64(b.N), "first-active")
				b.ReportMetric(float64(peak), "peak-active")
				b.ReportMetric(float64(active)/float64(b.N), "active-sum")
				b.ReportMetric(float64(glyphs)/float64(b.N*frames), "glyphs/frame")
			})
		}
	}
}

// Repeat an action while paused, after both states have been shown once.
// This measures rebuilding active lanes and the full player, including NG.
func BenchmarkNativeCommentRebuild(b *testing.B) {
	for _, action := range []string{"Seek", "Font", "NG"} {
		b.Run(action, func(b *testing.B) {
			w := replayCommentRequest(b, commentReplayJSON(15000, 25, 112, "Unique"))
			rows, err := nativeComments(b.Context(), w)
			if err != nil {
				b.Fatal(err)
			}
			stream, err := ui.NewVideoPlayer(danmakuTestVideo{image.NewRGBA(image.Rect(0, 0, 64, 36))})
			if err != nil {
				b.Fatal(err)
			}
			defer stream.Close()
			stream.Pause()
			n := &nativePlayer{stream: stream, recorded: true, showComments: true, allComments: rows, allCues: makeDanmakuCues(rows)}
			n.applyCommentNG(nil)
			n.seek(6*time.Second, "comment")
			p := &playerWindow{native: n}
			app := &browser{player: p}
			rec := ui.NewRecorder(func(c *ui.Context) { app.drawPlayer(p, c) }, ui.RecorderOptions{Width: 1280, Height: 720})
			defer rec.Close()
			blocked := map[commentAuthor]bool{{ID: "1"}: true}
			run := func(i int) {
				switch action {
				case "Seek":
					n.seek(time.Duration(12-6*(i%2))*time.Second, "comment")
				case "Font":
					n.danmaku.setFontSize(danmakuFontSize(39 - 13*(i%2)))
				case "NG":
					if i%2 == 0 {
						app.commentNG.blocked = blocked
					} else {
						app.commentNG.blocked = nil
					}
					n.applyCommentNG(app.commentNG.blocked)
				}
				rec.Frame(time.Duration(i) * time.Second / 60)
			}
			run(0)
			run(1)
			b.ReportAllocs()
			i := 2
			for b.Loop() {
				run(i)
				i++
			}
			if len(n.danmaku.active) == 0 || !stream.Paused() {
				b.Fatal("rebuild lost active comments or pause state")
			}
		})
	}
}
