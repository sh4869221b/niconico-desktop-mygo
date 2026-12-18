package main

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"image"
	"testing"
	"time"

	"github.com/sh4869221b/niconico-mygo-shared/mygo/ui"
)

// Encode the frame number in the video itself. A moving player clock alone
// would not detect a frozen bitmap behind the comments.
type numberedVideo struct{ next int }

func videoMarker(i int) []byte { return []byte{byte(32 + 8*i), 119, 173, 255} }

func (v *numberedVideo) Next() (ui.VideoFrame, error) {
	frame := image.NewRGBA(image.Rect(0, 0, 64, 36))
	frame.Pix = bytes.Repeat(videoMarker(v.next), 64*36)
	v.next++
	return ui.VideoFrame{Image: frame, Duration: 100 * time.Millisecond}, nil
}

func (v *numberedVideo) Rewind() error { v.next = 0; return nil }

func TestDanmakuMovingVideo(t *testing.T) {
	for _, cfg := range []struct {
		name              string
		step, burst, rate int
	}{
		{"Normal", 200, 0, 1},
		{"Opening", 40, 112, 1},
		{"Opening2x", 40, 112, 2},
	} {
		t.Run(cfg.name, func(t *testing.T) {
			rows, err := nativeComments(t.Context(), replayCommentRequest(t, commentReplayJSON(240, cfg.step, cfg.burst, "Unique")))
			if err != nil || len(rows) != 240 {
				t.Fatal("incomplete replay", len(rows), err)
			}
			// Equal timestamps must retain all three threads' wire order.
			index := 0
			for thread := range 3 {
				for id := thread; id < cfg.burst; id += 3 {
					want := fmt.Sprintf("弾幕テスト %04d！", id)
					if id%13 == 0 {
						want += "\n　歌詞"
					}
					if rows[index].VposMs != 0 || rows[index].Body != want {
						t.Fatalf("opening row %d = %q, want %q at zero", index, rows[index].Body, want)
					}
					index++
				}
			}
			stream, err := ui.NewVideoPlayer(&numberedVideo{})
			if err != nil {
				t.Fatal(err)
			}
			defer stream.Close()
			n := &nativePlayer{stream: stream, recorded: true, showComments: true,
				stagedComments: &nativeCommentData{rows: rows, cues: makeDanmakuCues(rows)}}
			n.setPlaybackRate(float64(cfg.rate))
			p := &playerWindow{native: n}
			app := &browser{player: p}
			view := ui.NewTesterWith(func(c *ui.Context) { app.drawPlayer(p, c) }, 960, 540, ui.TesterOptions{Now: time.Unix(1, 0)})
			for i := 0; i <= 10; i++ {
				if i != 0 {
					view.Advance(100 * time.Millisecond / time.Duration(cfg.rate))
				}
				// The decoder runs asynchronously. Keep simulation time fixed
				// until its picture reaches drawPlayer.
				deadline := time.Now().Add(2 * time.Second)
				for {
					view.Frame()
					if bytes.Contains(view.Image().Pix, bytes.Repeat(videoMarker(i), 8)) {
						break
					}
					if time.Now().After(deadline) {
						t.Fatalf("missing video frame %d at %v", i, stream.Position())
					}
					time.Sleep(time.Millisecond)
				}
				ms := int64(i) * 100
				if stream.Position().Milliseconds() != ms || n.danmaku.last != ms || len(n.danmaku.active) < max(1, cfg.burst) {
					t.Fatalf("frame %d player=%v overlay=%d active=%d", i, stream.Position(), n.danmaku.last, len(n.danmaku.active))
				}
				t.Logf("moving=%s ms=%d active=%d image=%x", cfg.name, ms, len(n.danmaku.active), sha256.Sum256(view.Image().Pix))
			}
		})
	}
}
