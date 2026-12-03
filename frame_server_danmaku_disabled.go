//go:build !windows || (!amd64 && !arm64) || !mygo_frameserver || !mygo_mf_owned_fixture || mygo_measure58

package main

import (
	"time"

	"github.com/egoist/mygo/ui"
)

func frameServerDanmakuTime(_ *ui.VideoPlayer, current time.Duration) time.Duration { return current }
