//go:build amd64 || arm64

package main

import (
	"fmt"
	"testing"

	"github.com/sh4869221b/niconico-mygo-shared/danmaku"
	"github.com/sh4869221b/niconico-mygo-shared/mygo/ui"
)

func TestStartDirectWriteExtentParity(t *testing.T) {
	// The UI will have drawn its chrome before it starts a background batch.
	sharedDanmakuExtent("起動", ui.Font{Family: "Arial", Size: 26, Lang: "ja"}, 0, false)
	extent, closeMeasure := ui.MeasureSystemTextApart()
	if extent == nil {
		t.Fatal("isolated DirectWrite system unavailable")
	}
	defer closeMeasure()
	for _, sample := range []string{
		"ASCII and 123",
		"漢字　𠮷・é・👩‍💻・مرحبا・がぎぐ   ",
		"🧑‍💻 AB  مرحبا\n　固定コメント\n نهاية 𠮷",
		"横に長い固定コメント👩‍💻 これは縮小を確認する合成文字です",
	} {
		for _, fixed := range []bool{false, true} {
			for _, width := range []float32{112, 300, 750} {
				for _, size := range []danmakuFontSize{15, 26, 39} {
					t.Run(fmt.Sprintf("%s/%t/%v/%v", sample, fixed, width, size), func(t *testing.T) {
						key := danmaku.MeasureKey{Body: sample, Size: 38, Fixed: fixed}
						want := measureDanmaku(key, width, 420, size, sharedDanmakuExtent)
						got := measureDanmaku(key, width, 420, size, extent)
						if got != want || got.Width <= 0 {
							t.Fatalf("received %+v, expected %+v", got, want)
						}
					})
				}
			}
		}
	}
}
