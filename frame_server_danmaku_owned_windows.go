//go:build (amd64 || arm64) && mygo_frameserver && mygo_mf_owned_fixture && !mygo_measure58

package main

import (
	"time"

	"github.com/egoist/mygo/ui"
)

// The generated fixture registers this callback. An ordinary player never
// uses an estimated position for comments, seeking, progress or audio.
var ownedFixtureDanmakuTime func(*ui.VideoPlayer, time.Duration) time.Duration

func frameServerDanmakuTime(player *ui.VideoPlayer, confirmed time.Duration) time.Duration {
	if ownedFixtureDanmakuTime != nil {
		return ownedFixtureDanmakuTime(player, confirmed)
	}
	return confirmed
}
