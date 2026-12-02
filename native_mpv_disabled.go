//go:build !mygo_experiment_mpv || !windows || !amd64

package main

import (
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/video"
)

func nativeVideoBackend() string { return "Windows の動画再生機能" }

func openNativeVideo(url string, _ time.Time) (*ui.VideoPlayer, func() string, func() video.MPVTerminal, error) {
	s, err := video.OpenURL(url)
	return s, nil, nil, err
}

func startNativeExperiment([]string) bool                                            { return false }
func (*browser) openNativeFixture(*playerWindow, *nativePlayer, *nativeQualityState) {}
