package main

import (
	"image"
	"image/color"
	"image/draw"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestNativeComparisonUILayout(t *testing.T) {
	const status = "Synthetic libmpv diagnostic"
	videoColor := color.RGBA{R: 34, G: 215, B: 91, A: 255}
	frame := image.NewRGBA(image.Rect(0, 0, 160, 90))
	draw.Draw(frame, frame.Bounds(), image.NewUniform(videoColor), image.Point{}, draw.Src)
	type geometry struct {
		video, cue             image.Rectangle
		viewport, list, follow ui.Rect
		followedRow            int
	}
	type snapshot struct {
		geometry
		panelVisible bool
		statusReads  int
	}
	for _, tc := range []struct {
		name          string
		width, height int
		scale         float32
	}{
		{"wide", 1044, 661, 1},
		{"compact at 125 percent", 700, 480, 1.25},
	} {
		t.Run(tc.name, func(t *testing.T) {
			capture := func(libmpv, comparison bool) snapshot {
				t.Helper()
				stream, err := ui.NewVideoPlayer(danmakuTestVideo{frame})
				if err != nil {
					t.Fatal(err)
				}
				defer stream.Close()
				comments := []timedComment{
					{Body: "合成行 A", VposMs: 0},
					{Body: "合成行 B", VposMs: 1000},
					{Body: "合成行 C", VposMs: 2000, Commands: []string{"ue", "red", "big"}},
				}
				n := &nativePlayer{stream: stream, recorded: true, displayPending: true, backendLabel: "Windows の動画再生機能",
					allComments: comments, allCues: makeDanmakuCues(comments)}
				n.applyCommentNG(nil)
				result := snapshot{}
				if libmpv {
					n.backendLabel = "libmpv"
					n.backendDiagnostic = func() string {
						result.statusReads++
						return status + strings.Repeat(" hardware audio rendered", 12)
					}
				}
				p := &playerWindow{native: n}
				b := &browser{player: p, nativeComparisonUI: comparison, nativeDisplay: nativeDisplayPreferences{Danmaku: "show"}}
				view := ui.NewTesterWith(func(c *ui.Context) { b.drawPlayer(p, c) }, tc.width, tc.height,
					ui.TesterOptions{Now: time.Unix(10, 0), Preferences: ui.Preferences{ReduceMotion: true}})
				view.SetScale(tc.scale)
				stream.Seek(2250 * time.Millisecond)
				view.Frame()
				var listVisible, followVisible bool
				result.list, listVisible = view.Find("コメント一覧の行")
				result.follow, followVisible = view.Find("追従を停止")
				result.viewport, result.followedRow = n.commentViewport, n.follow.lastRow
				if !listVisible || !followVisible || !n.showComments || n.hideCommentPanel || n.follow.manual || !n.follow.positioned || n.follow.lastRow != 2 {
					t.Fatal("video did not run with danmaku, comment list and active follow")
				}
				pixels := view.Image()
				for y := pixels.Rect.Min.Y; y < pixels.Rect.Max.Y; y++ {
					for x := pixels.Rect.Min.X; x < pixels.Rect.Max.X; x++ {
						pixel := pixels.RGBAAt(x, y)
						switch {
						case pixel == videoColor:
							result.video = result.video.Union(image.Rect(x, y, x+1, y+1))
						case pixel.R > 180 && pixel.G < 80 && pixel.B < 80:
							result.cue = result.cue.Union(image.Rect(x, y, x+1, y+1))
						}
					}
				}
				if result.video.Empty() || result.cue.Empty() {
					t.Fatalf("missing synthetic rendered evidence: video %v, cue %v", result.video, result.cue)
				}
				result.panelVisible = view.HasText(status)
				return result
			}
			mf := capture(false, true)
			mpv := capture(true, true)
			if mf.geometry != mpv.geometry || mpv.panelVisible || mpv.statusReads != 0 {
				t.Fatalf("opt-in lanes differ: MF %+v, libmpv %+v", mf, mpv)
			}
			defaultMF := capture(false, false)
			defaultMPV := capture(true, false)
			if defaultMF != mf || !defaultMPV.panelVisible || defaultMPV.statusReads == 0 || defaultMPV.video == mpv.video {
				t.Fatalf("ordinary mode did not preserve the backend panel and its geometry: MF %+v, libmpv %+v", defaultMF, defaultMPV)
			}
		})
	}
}
