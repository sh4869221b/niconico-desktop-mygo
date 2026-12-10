//go:build mygo_experiment_mpv

package main

import (
	"time"

	"github.com/egoist/mygo/ui"
)

func syntheticMPVPlayer(s *ui.VideoPlayer) *nativePlayer {
	return &nativePlayer{stream: s, showComments: true, comments: makeDanmakuCues([]timedComment{
		{Body: "合成 A", VposMs: 1500}, {Body: "合成 B", VposMs: 2700}, {Body: "合成 C", VposMs: 5100},
	})}
}

func drawSyntheticMPV(c *ui.Context, n *nativePlayer, position time.Duration) bool {
	drawNativeVideo(c, n, position)
	return len(n.danmaku.active) > 0
}
