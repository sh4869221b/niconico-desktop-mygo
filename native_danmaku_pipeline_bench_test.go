package main

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"image"
	"io"
	"net/http"
	"runtime"
	"slices"
	"strconv"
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
			} else if variety == "RTL" {
				prefix = "مرحبا"
			} else if variety == "Scripts" {
				// Include escaped controls on the wire. The player formats
				// the list text before constructing the overlay.
				text := [...]string{`  上\t段\r\n　下\u0000段`, `한글カナ`, `שלום مرحبا`, `a\u0301　字`, `🌐🦆✨`, `歌詞\n\n  三行目`}
				prefix = text[i%len(text)]
			}
			cmd := `["white"]`
			author := strconv.Itoa(i%53 + 1)
			if variety == "Anonymous" {
				author, cmd = fmt.Sprintf("nvc:%027d", i%53+1), `["184"]`
			}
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
			if variety == "Padded" {
				end = "　 " + end
			}
			fmt.Fprintf(&data, `{"no":%d,"body":"%s %04d！%s","vposMs":%d,"commands":%s,"userId":"%s","isPremium":false}`, i, prefix, id, end, ms, cmd, author)
		}
		data.WriteString(`]}`)
	}
	data.WriteString(`]}}`)
	return data.String()
}

func replayCommentRequest(b testing.TB, data string) watchData {
	return replayCommentTransport(b, func(*http.Request) (*http.Response, error) { return testResponse(200, data), nil })
}

func replayCommentTransport(b testing.TB, transport requestFunc) watchData {
	previous := http.DefaultTransport
	b.Cleanup(func() { http.DefaultTransport = previous })
	http.DefaultTransport = transport
	var w watchData
	w.Video.ID = "sm9"
	w.Comment.NVComment.Server = "https://nvcomment.nicovideo.jp"
	w.Comment.NVComment.Params = []byte("{}")
	w.Comment.NVComment.ThreadKey = "fixture"
	return w
}

func BenchmarkCommentRequest(b *testing.B)          { benchmarkRequest(b, "Unique") }
func BenchmarkAnonymousCommentRequest(b *testing.B) { benchmarkRequest(b, "Anonymous") }

// Extra post fields are common even though only four affect the overlay.
func replayCommentMetadata() string {
	data := commentReplayJSON(nativeCommentLimit, 10, 112, "Unique")
	return strings.ReplaceAll(data, `"isPremium":false`,
		`"isPremium":false,"nicoruId":null,"source":"nicoru","score":0,"postedAt":"2020-03-10","sharedNgLevel":"NONE","isMyPost":false,"nicoruCount":0`)
}

func BenchmarkCommentMetadata(b *testing.B) {
	raw := []byte(replayCommentMetadata())
	b.ReportAllocs()
	for b.Loop() {
		rows, err := decodeNativeCommentRows(raw, "sm9")
		if err != nil || len(rows) != nativeCommentLimit {
			b.Fatal("incomplete metadata response", err)
		}
	}
}

// Limit the size of individual reads without adding any network delay.
type commentReads struct{ io.Reader }

func (r commentReads) Read(p []byte) (int, error) { return r.Reader.Read(p[:min(len(p), 913)]) }

// The same player request with a known length, short reads, and extra
// server metadata. The fixture and replacement transport are not timed.
func BenchmarkCommentResponse(b *testing.B) {
	for _, kind := range []string{"Small", "Known", "ShortReads", "Metadata", "Large"} {
		b.Run(kind, func(b *testing.B) {
			n := nativeCommentLimit
			var data string
			switch kind {
			case "Small":
				n = 1200
				data = commentReplayJSON(n, 10, 112, "Unique")
			case "Known", "ShortReads":
				data = commentReplayJSON(n, 10, 112, "Unique")
			case "Metadata":
				data = replayCommentMetadata()
			case "Large":
				data = strings.ReplaceAll(replayCommentMetadata(), `"isPremium":false`, `"isPremium":false,"extra":"`+strings.Repeat("a", 232)+`"`)
			}
			w := replayCommentTransport(b, func(*http.Request) (*http.Response, error) {
				r := testResponse(200, data)
				r.ContentLength = -1
				if kind == "Known" {
					r.ContentLength = int64(len(data))
				}
				if kind == "ShortReads" {
					r.Body = io.NopCloser(commentReads{r.Body})
				}
				return r, nil
			})
			b.SetBytes(int64(len(data)))
			b.ReportAllocs()
			for b.Loop() {
				rows, err := nativeComments(b.Context(), w)
				if err != nil || len(rows) != n || rows[0].VposMs != 0 || rows[n-1].VposMs != int64(n-112)*10 {
					b.Fatal("incomplete response", err)
				}
			}
		})
	}
}

func benchmarkRequest(b *testing.B, variety string) {
	const step, burst = 10, 112
	w := replayCommentRequest(b, commentReplayJSON(nativeCommentLimit, step, burst, variety))
	b.ReportAllocs()
	for b.Loop() {
		rows, err := nativeComments(b.Context(), w)
		if err != nil || len(rows) != nativeCommentLimit || rows[1].VposMs != 0 || rows[len(rows)-1].VposMs != (nativeCommentLimit-burst)*step {
			b.Fatal("invalid response", err)
		}
		if (rows[0].author.Video == w.Video.ID) != (variety == "Anonymous") {
			b.Fatal("wrong author scope")
		}
	}
}

// Run with -benchtime=1x -count=5. Each operation builds a new player,
// installs the response and records 5s at 60 Hz including the comment list
// and lookahead. The first frame is timed separately. Track the source
// bytes of D3D11's texture updates after each timed frame, including dirty
// rectangles and full replacements. There is no network, media startup,
// CPU raster of the scene, GPU submission or Present.
func BenchmarkNativeCommentReplay(b *testing.B) {
	benchmarkNativeCommentReplay(b, 1280, 720, false)
}

func BenchmarkNativeCommentReplayFullHD(b *testing.B) {
	benchmarkNativeCommentReplay(b, 1920, 1080, false)
}

// Run for three complete lifetimes of a moving label. The last three
// seconds have no comments left from the initial set.
func BenchmarkNativeCommentSustained(b *testing.B) {
	b.Run("720p", func(b *testing.B) { benchmarkNativeCommentReplay(b, 1280, 720, true) })
	b.Run("1080p", func(b *testing.B) { benchmarkNativeCommentReplay(b, 1920, 1080, true) })
}

// At the exact start of a moving comment it can already have a lane
// while its box is still outside the right edge. Count boxes that pass
// the player clip separately from active cues and individual glyphs.
func replayFrameCounts(d *danmakuOverlay, glyphs int) [3]uint32 {
	labels := 0
	for i := range d.active {
		item := &d.active[i]
		x := (d.width - item.width) / 2
		if item.style.position == scrollComment {
			x = item.x(d.last, d.width)
		}
		if x < d.width && x+item.width > 0 {
			labels++
		}
	}
	return [3]uint32{uint32(len(d.active)), uint32(labels), uint32(glyphs)}
}

func benchmarkNativeCommentReplay(b *testing.B, width, height int, sustained bool) {
	for _, cfg := range []struct {
		name                 string
		step, burst          int
		initial, peak, total int
	}{
		{"Normal", 200, 0, 5, 20, 4537},
		{"Opening", 40, 112, 133, 207, 42101},
		{"Dense", 10, 0, 86, 386, 88655},
	} {
		// Distinguish varied lines that reuse digits from lines that
		// keep bringing new CJK glyphs into the atlases.
		for _, label := range []string{"Repeated", "Unique", "CJK"} {
			count, frames := 1200, 300
			if sustained {
				if cfg.name != "Dense" || label != "CJK" {
					continue
				}
				count, frames, cfg.total = 1800, 720, 250194
			}
			b.Run(cfg.name+"/"+label, func(b *testing.B) {
				w := replayCommentRequest(b, commentReplayJSON(count, cfg.step, cfg.burst, label))
				now := replayClock(b)
				var first, load time.Duration
				var initial, peak, active, glyphs, rebuilds, atlasBytes int
				var firstLabels, peakLabels, labels int
				var reloadBytes, uploadBytes int64
				var calls int
				var updates, maskRebuilds, colorRebuilds uint64
				durations := make([]time.Duration, 0, b.N*frames)
				var live int64
				counts := make([][3]uint32, frames+1)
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
					rec := ui.NewRecorder(func() { app.drawPlayer(p) }, ui.RecorderOptions{Width: width, Height: height})
					b.StartTimer()
					t0 := now()
					rows, err := nativeComments(b.Context(), w)
					if err != nil || len(rows) != count {
						b.Fatal(len(rows), err)
					}
					data := &nativeCommentData{rows: rows, cues: makeDanmakuCues(rows)}
					for i := range rows {
						rows[i].Commands = nil
					}
					t1 := now()
					load += t1 - t0
					frame := rec.Frame(0, func() { n.acceptCommentData(data, nil) })
					first += now() - t1
					counts[0] = replayFrameCounts(&n.danmaku, len(frame.Glyphs))
					firstLabels += int(counts[0][1])
					mask, color := frame.MaskAtlas, frame.ColorAtlas
					mg, cg := mask.Generation(), color.Generation()
					mv, cv := mask.Version(), color.Version()
					initial += len(n.danmaku.active)
					for i := 1; i <= frames; i++ {
						start := now()
						scene := rec.Frame(time.Duration(i)*time.Second/60, nil)
						durations = append(durations, now()-start)
						counts[i] = replayFrameCounts(&n.danmaku, len(scene.Glyphs))
						peakLabels = max(peakLabels, int(counts[i][1]))
						labels += int(counts[i][1])
						peak = max(peak, len(n.danmaku.active))
						active += len(n.danmaku.active)
						glyphs += len(scene.Glyphs)
						rects, full := mask.Changes(mg, mv)
						calls += countTransfers(rects, full)
						uploadBytes += textureUpdateBytes(rects, full, len(mask.Pix), mask.BPP)
						rects, full = color.Changes(cg, cv)
						calls += countTransfers(rects, full)
						uploadBytes += textureUpdateBytes(rects, full, len(color.Pix), color.BPP)
						updates += mask.Version() - mv + color.Version() - cv
						mv, cv = mask.Version(), color.Version()
						if mask.Generation() != mg || color.Generation() != cg {
							// Count generation changes visible at frame boundaries.
							// The renderer replaces that texture in full.
							if mask.Generation() != mg {
								reloadBytes += int64(len(mask.Pix))
							}
							if color.Generation() != cg {
								reloadBytes += int64(len(color.Pix))
							}
							rebuilds++
							maskRebuilds += mask.Generation() - mg
							colorRebuilds += color.Generation() - cg
							mg, cg = mask.Generation(), color.Generation()
						}
					}
					atlasBytes += len(mask.Pix) + len(color.Pix)
					b.StopTimer()
					if n.danmaku.last < int64(frames*1000/60-20) || len(n.commentRows) != len(rows) || peak == 0 {
						b.Fatal("incomplete playback", n.danmaku.last, peak)
					}
					runtime.GC()
					runtime.ReadMemStats(&after)
					runtime.KeepAlive(n)
					live += int64(after.HeapAlloc) - int64(before.HeapAlloc)
					rec.Close()
					stream.Close()
				}
				if initial != b.N*cfg.initial || peak != cfg.peak || active != b.N*cfg.total {
					b.Fatalf("unexpected comment workload: first=%d peak=%d total=%d for %d replays", initial, peak, active, b.N)
				}
				// Compare each frame in the paired runs, including the glyphs
				// clipped at the edges. Exclude hashing from the timers.
				sum := sha256.New()
				if err := binary.Write(sum, binary.LittleEndian, counts); err != nil {
					b.Fatal(err)
				}
				b.Logf("frame-counts=%s %x", b.Name(), sum.Sum(nil))
				if sustained {
					const last = 3 * 60
					var elapsed time.Duration
					tail := make([]time.Duration, 0, last*b.N)
					for end := frames; end <= len(durations); end += frames {
						tail = append(tail, durations[end-last:end]...)
					}
					for _, d := range tail {
						elapsed += d
					}
					slices.Sort(tail)
					b.ReportMetric(float64(elapsed)/1e6/float64(b.N), "last3-ms")
					b.ReportMetric(float64(tail[(len(tail)*95+99)/100-1])/1e6, "last3-p95-ms")
				}
				slices.Sort(durations)
				b.ReportMetric(float64(load)/1e6/float64(b.N), "load-ms")
				b.ReportMetric(float64(first)/1e6/float64(b.N), "first-ms")
				for _, pct := range []int{50, 95, 99, 100} {
					b.ReportMetric(float64(durations[(len(durations)*pct+99)/100-1])/1e6, fmt.Sprintf("p%d-ms", pct))
				}
				b.ReportMetric(float64(live)/float64(b.N)/(1<<20), "heap-MiB")
				b.ReportMetric(float64(rebuilds)/float64(b.N), "atlas-refresh")
				b.ReportMetric(float64(updates)/float64(b.N), "atlas-changes")
				b.ReportMetric(float64(calls)/float64(b.N), "atlas-calls")
				b.ReportMetric(float64(maskRebuilds)/float64(b.N), "mask-generations")
				b.ReportMetric(float64(colorRebuilds)/float64(b.N), "color-generations")
				b.ReportMetric(float64(reloadBytes)/float64(b.N)/(1<<20), "atlas-reload-MiB")
				b.ReportMetric(float64(uploadBytes)/float64(b.N)/(1<<20), "atlas-upload-MiB")
				b.ReportMetric(float64(atlasBytes)/float64(b.N)/(1<<20), "atlas-MiB")
				b.ReportMetric(float64(initial)/float64(b.N), "first-active")
				b.ReportMetric(float64(peak), "peak-active")
				b.ReportMetric(float64(active)/float64(b.N), "active-sum")
				b.ReportMetric(float64(firstLabels)/float64(b.N), "first-labels")
				b.ReportMetric(float64(peakLabels), "peak-labels")
				b.ReportMetric(float64(labels)/float64(b.N), "labels-sum")
				b.ReportMetric(float64(glyphs)/float64(b.N*frames), "glyphs/frame")
			})
		}
	}
}

func countTransfers(rects []image.Rectangle, full bool) int {
	if full {
		return 1
	}
	return len(rects)
}

func textureUpdateBytes(rects []image.Rectangle, full bool, size, bpp int) int64 {
	if full {
		return int64(size)
	}
	var bytes int64
	for _, r := range rects {
		bytes += int64(r.Dx() * r.Dy() * bpp)
	}
	return bytes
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
			rec := ui.NewRecorder(func() { app.drawPlayer(p) }, ui.RecorderOptions{Width: 1280, Height: 720})
			defer rec.Close()
			blocked := map[commentAuthor]bool{{ID: "1"}: true}
			run := func(i int) {
				switch action {
				case "Seek":
					n.seek(time.Duration(12-6*(i%2))*time.Second, "comment")
				case "Font":
					n.setDanmakuFontSize(danmakuFontSize(39 - 13*(i%2)))
				case "NG":
					if i%2 == 0 {
						app.commentNG.blocked = blocked
					} else {
						app.commentNG.blocked = nil
					}
					n.applyCommentNG(app.commentNG.blocked)
				}
				rec.Frame(time.Duration(i)*time.Second/60, nil)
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

// Check the player's own clock, ordered overlay and rendered output while
// applying the same actions as the controls. Compare hashes on one host.
func TestDanmakuPlayerTimeline(t *testing.T) {
	for _, cfg := range []struct {
		name               string
		count, step, burst int
		variety            string
	}{
		{"Mixed", 340, 50, 32, "Unique"},
		{"OpeningCJK", 540, 40, 112, "CJK"},
		{"Dense", 1300, 10, 0, "Unique"},
		{"Scripts", 280, 55, 24, "Scripts"},
	} {
		t.Run(cfg.name, func(t *testing.T) {
			checkPlayerTimeline(t, commentReplayJSON(cfg.count, cfg.step, cfg.burst, cfg.variety))
		})
	}
}

func checkPlayerTimeline(t *testing.T, data string) {
	w := replayCommentRequest(t, data)
	rows, err := nativeComments(t.Context(), w)
	if err != nil {
		t.Fatal(err)
	}
	stream, err := ui.NewVideoPlayer(danmakuTestVideo{image.NewRGBA(image.Rect(0, 0, 64, 36))})
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	n := &nativePlayer{stream: stream, recorded: true, showComments: true,
		stagedComments: &nativeCommentData{rows: rows, cues: makeDanmakuCues(rows)}}
	p := &playerWindow{native: n}
	app := &browser{player: p}
	view := ui.NewTesterWith(func() { app.drawPlayer(p) }, 960, 540, ui.TesterOptions{Now: time.Unix(1, 0)})
	check := func(delta, wantMS int64) {
		t.Helper()
		view.FrameAfter(time.Duration(delta) * time.Millisecond)
		d := &n.danmaku
		if d.last != wantMS || stream.Position().Milliseconds() != wantMS {
			t.Fatalf("at %d ms, player %v, overlay %d ms", wantMS, stream.Position(), d.last)
		}
		i := 0
		var visible []timedComment
		for _, row := range n.allComments {
			if !app.commentNG.blocked[row.author] {
				visible = append(visible, row)
			}
		}
		for _, c := range makeDanmakuCues(visible) {
			if c.start <= wantMS && wantMS < c.end {
				if i >= len(d.active) || d.active[i].body != c.body || d.active[i].style != c.style || d.active[i].start != c.start || d.active[i].end != c.end {
					t.Fatalf("at %d ms, missing or reordered cue %d", wantMS, i)
				}
				i++
			}
		}
		if i == 0 || len(d.active) != i {
			t.Fatalf("at %d ms, active=%d want %d", wantMS, len(d.active), i)
		}
		t.Logf("scale=player %dms active=%d image=%x", wantMS, i, sha256.Sum256(view.Image().Pix))
	}
	check(0, 0)
	check(500, 500)
	n.setPlaybackRate(2)
	check(250, 1000)
	n.setPlaybackRate(0.5)
	check(500, 1250)
	stream.Pause()
	view.FrameAfter(0)
	check(400, 1250)
	n.seek(8*time.Second, "comment")
	check(0, 8000)
	n.setDanmakuFontSize(39)
	check(0, 8000)
	app.commentNG.blocked = map[commentAuthor]bool{{ID: "1"}: true}
	n.applyCommentNG(app.commentNG.blocked)
	check(0, 8000)
	app.commentNG.blocked = nil
	n.applyCommentNG(nil)
	n.seek(700*time.Millisecond, "comment")
	check(0, 700)
	n.setPlaybackRate(1)
	stream.Play()
	view.FrameAfter(0)
	check(500, 1200)
}

// Separate the worker's isolated DirectWrite work from UI time. Use a
// completed batch to make its contents deterministic across revisions.
// The real worker is asynchronous, can publish a prefix, and has a budget.
func BenchmarkDanmakuPreparedStart(b *testing.B) {
	if !ui.CanMeasureSystemTextApart() {
		b.Skip("requires the isolated DirectWrite measurer")
	}
	rows, err := nativeComments(b.Context(), replayCommentRequest(b, commentReplayJSON(1200, 40, 112, "Unique")))
	if err != nil {
		b.Fatal(err)
	}
	cues := makeDanmakuCues(rows)
	r := ui.Rect{W: 960, H: 540}
	now := replayClock(b)
	var worker, first time.Duration
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		var d danmakuOverlay
		t := now()
		extent, closeMeasure := ui.MeasureSystemTextApart()
		if extent == nil {
			b.Fatal("no isolated shaper")
		}
		w := &danmakuStartWork{view: startView(r, 64, 36, 1, 26), started: time.Now()}
		w.run(startMeasureKeys(cues, 0, nil), extent, func() bool { return true })
		closeMeasure()
		worker += now() - t
		batch := &danmakuStartBatch{entries: w.snapshot(), throughMS: startMetricsWindow.Milliseconds()}
		rec := ui.NewRecorder(func() { danmakuTestLayer(func(p *ui.Painter) { d.paintWithStart(p, r, cues, 0, batch) }) }, ui.RecorderOptions{Width: 960, Height: 540})
		t = now()
		rec.Frame(0, nil)
		first += now() - t
		rec.Close()
		if w.published.Load() != startMetricsLimit || len(batch.entries) != 0 || len(d.active) != 133 {
			b.Fatal("unexpected prepared opening", w.published.Load(), len(batch.entries), len(d.active))
		}
	}
	b.ReportMetric(float64(worker)/float64(b.N)/1e6, "worker-ms")
	b.ReportMetric(float64(first)/float64(b.N)/1e6, "ui-ms")
}

// Isolate placement from text measurement and UI work after a seek.
func BenchmarkDanmakuSeekLanes(b *testing.B) {
	for _, p := range []struct {
		name string
		step int64
	}{{"Burst", 0}, {"Dense", 10}, {"Seek", 25}, {"Normal", 200}} {
		b.Run(p.name, func(b *testing.B) {
			boxes := make([]commentBox, 320)
			for i := range boxes {
				at := int64(i) * p.step
				boxes[i] = commentBox{start: at, end: at + scrollLifetime, width: float32(150 + i%16*24), height: float32(36 + i%3*16)}
			}
			var lanes commentLanes
			lanes.reset(540)
			b.ReportAllocs()
			for b.Loop() {
				lanes.reset(540)
				for i, c := range boxes {
					pos := scrollComment
					if i%13 == 0 {
						pos = topComment
					} else if i%13 == 1 {
						pos = bottomComment
					}
					lanes.place(c, pos, 960, 540)
				}
			}
		})
	}
}

// Fixed, overlapping multiline captions. Vary timestamps without changing
// the number of visible cues. Each line must keep its own baseline.
func BenchmarkDanmakuLyrics(b *testing.B) {
	rows := make([]timedComment, 96)
	for i := range rows {
		rows[i] = timedComment{Body: fmt.Sprintf("歌詞 %d　星空の下で\n次の行　ひとつずつ", i%17), VposMs: int64(i * 5), Commands: []string{"ue", "red"}}
		if i%3 == 0 {
			rows[i].Commands = []string{"shita", "big", "yellow"}
		}
	}
	cues := makeDanmakuCues(rows)
	var d danmakuOverlay
	ms := int64(600)
	r := ui.Rect{W: 960, H: 540}
	var layer ui.Element
	rec := ui.NewRecorder(func() { layer = danmakuTestLayer(func(p *ui.Painter) { d.paint(p, r, cues, ms) }) }, ui.RecorderOptions{Width: 960, Height: 540})
	defer rec.Close()
	frame := rec.Frame(0, nil)
	glyphs := len(frame.Glyphs)
	b.ReportAllocs()
	i := 0
	for b.Loop() {
		i++
		ms = 600 + int64(i%1600)
		frame = rec.Frame(time.Duration(i)*time.Second/60, func() { layer.Repaint() })
		if len(d.active) != len(rows) || len(frame.Glyphs) != glyphs {
			b.Fatal("different lyric count")
		}
	}
	b.ReportMetric(float64(glyphs), "glyphs/frame")
}

// Extreme admission case. All 15,000 retained rows are visible on one
// frame, including the fixed rows whose timestamp matches the moving rows.
func BenchmarkNativeCommentLimit(b *testing.B) {
	// The last two cases use the width-aware layout. Force eviction
	// from the common text cache before the very next frame.
	for _, kind := range []string{"Repeated", "Unique", "Padded", "RTL"} {
		b.Run(kind, func(b *testing.B) {
			const count = nativeCommentLimit + 3
			w := replayCommentRequest(b, commentReplayJSON(count, 10, count, kind))
			rows, err := nativeComments(b.Context(), w)
			if err != nil || len(rows) != nativeCommentLimit {
				b.Fatal(len(rows), err)
			}
			cues := makeDanmakuCues(rows)
			now := replayClock(b)
			var first, next, seek, filter, restore time.Duration
			var live int64
			digest := sha256.New()
			blocked := map[commentAuthor]bool{{ID: "1"}: true}
			remaining := 0
			for _, r := range rows {
				if !blocked[r.author] {
					remaining++
				}
			}
			glyphs := 0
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
				n := &nativePlayer{stream: stream, recorded: true, showComments: true, stagedComments: &nativeCommentData{rows: rows, cues: cues}}
				p := &playerWindow{native: n}
				app := &browser{player: p}
				rec := ui.NewRecorder(func() { app.drawPlayer(p) }, ui.RecorderOptions{Width: 1920, Height: 1080})
				b.StartTimer()
				start := now()
				frame := rec.Frame(0, nil)
				one := now()
				a, g := len(n.danmaku.active), len(frame.Glyphs)
				frame = rec.Frame(time.Second, nil)
				two := now()
				b.StopTimer()
				first += one - start
				next += two - one
				if a != nativeCommentLimit || len(n.danmaku.active) != nativeCommentLimit || len(n.commentRows) != nativeCommentLimit || n.danmaku.last != 1000 {
					b.Fatal("incomplete simultaneous burst", a, len(n.danmaku.active), len(n.commentRows), n.danmaku.last)
				}
				glyphs += g + len(frame.Glyphs)
				secondGlyphs := len(frame.Glyphs)
				// Report overlapping seeks and NG edits separately from
				// the timed first two frames and their allocations.
				stream.Pause()
				rec.Frame(time.Second, nil) // settle pause before advancing the recorder clock
				at := now()
				n.seek(500*time.Millisecond, "comment")
				rec.Frame(2*time.Second, nil)
				seek += now() - at
				if len(n.danmaku.active) != nativeCommentLimit || n.danmaku.last != 500 {
					b.Fatal("backward seek lost visible cues", n.danmaku.last, len(n.danmaku.active), stream.Position(), stream.Paused())
				}
				at = now()
				n.applyCommentNG(blocked)
				rec.Frame(3*time.Second, nil)
				filter += now() - at
				if remaining == nativeCommentLimit || len(n.danmaku.active) != remaining || len(n.commentRows) != remaining {
					b.Fatal("incorrect NG count")
				}
				at = now()
				n.applyCommentNG(nil)
				restored := rec.Frame(4*time.Second, nil)
				restore += now() - at
				if !stream.Paused() || n.danmaku.last != 500 || len(n.danmaku.active) != nativeCommentLimit {
					b.Fatal("NG restore changed playback or visible cues")
				}
				// Account for all retained layouts after an edit. The input
				// rows and cues already existed before creating this player.
				runtime.GC()
				runtime.ReadMemStats(&after)
				live += int64(after.HeapAlloc) - int64(before.HeapAlloc)
				digest.Reset()
				fmt.Fprintln(digest, g, secondGlyphs)
				// The same box can still have different glyph origins (RTL
				// and trailing spaces). Check all the visible strokes and fills
				// after restoring NG. Texture locations can move on a repack.
				for part := range slices.Chunk(restored.Glyphs, 4096) {
					ordered := slices.Clone(part)
					for i := range ordered {
						ordered[i].U, ordered[i].V = 0, 0
					}
					if err := binary.Write(digest, binary.LittleEndian, ordered); err != nil {
						b.Fatal(err)
					}
				}
				for i, c := range cues {
					got := n.danmaku.active[i]
					if got.body != c.body || got.style != c.style || got.start != c.start || got.end != c.end {
						b.Fatalf("reordered cue %d", i)
					}
					fmt.Fprintf(digest, "%q %v %d %d %g %g %g %g\n", got.body, got.style,
						got.start, got.end, got.fontSize, got.width, got.height, got.y)
				}
				rec.Close()
				stream.Close()
			}
			b.Logf("burst-layout=%s %x", kind, digest.Sum(nil))
			b.ReportMetric(float64(live)/float64(b.N)/(1<<20), "heap-MiB")
			b.ReportMetric(float64(first)/1e6/float64(b.N), "first-ms")
			b.ReportMetric(float64(next)/1e6/float64(b.N), "next-ms")
			b.ReportMetric(float64(seek)/1e6/float64(b.N), "seek-ms")
			b.ReportMetric(float64(filter)/1e6/float64(b.N), "filter-ms")
			b.ReportMetric(float64(restore)/1e6/float64(b.N), "restore-ms")
			b.ReportMetric(float64(glyphs)/float64(b.N*2), "glyphs/frame")
		})
	}
}

// Measure the first layout and paint of different fixed comments.
// BenchmarkDanmakuLyrics reuses the same labels on subsequent frames.
func BenchmarkDanmakuSubtitles(b *testing.B) {
	for _, kind := range []string{"Single", "Multiline"} {
		b.Run(kind, func(b *testing.B) {
			rows := make([]timedComment, 256)
			for i := range rows {
				body := fmt.Sprintf("字幕 %04d　星空の下で", i)
				if kind == "Multiline" {
					body += "\n次の行　ひとつずつ"
				}
				rows[i] = timedComment{Body: body, Commands: []string{"ue", "red"}}
				if i%3 == 0 {
					rows[i].Commands = []string{"shita", "big", "yellow"}
				}
			}
			cues := makeDanmakuCues(rows)
			r := ui.Rect{W: 960, H: 540}
			glyphs := 0
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				b.StopTimer()
				var d danmakuOverlay
				rec := ui.NewRecorder(func() { danmakuTestLayer(func(p *ui.Painter) { d.paint(p, r, cues, 0) }) }, ui.RecorderOptions{Width: 960, Height: 540})
				b.StartTimer()
				frame := rec.Frame(0, nil)
				b.StopTimer()
				if len(d.active) != len(rows) {
					b.Fatalf("active=%d", len(d.active))
				}
				glyphs += len(frame.Glyphs)
				if b.N == 1 {
					// Equal-size atlas entries can swap positions on a repack.
					// Check every ordered glyph at its final screen coordinates.
					ordered := slices.Clone(frame.Glyphs)
					for i := range ordered {
						ordered[i].U, ordered[i].V = 0, 0
					}
					sum := sha256.New()
					if err := binary.Write(sum, binary.LittleEndian, ordered); err != nil {
						b.Fatal(err)
					}
					b.Logf("subtitle-layout=%s %x", kind, sum.Sum(nil))
				}
				rec.Close()
			}
			b.ReportMetric(float64(glyphs)/float64(b.N), "glyphs/frame")
		})
	}
}
