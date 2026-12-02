//go:build !mygo_experiment_mpv || !windows || !amd64

package main

import (
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/video"
)

func nativeVideoBackend() string { return "Windows の動画再生機能" }

func openNativeVideo(url string) (*ui.VideoPlayer, func() string, error) {
	s, err := video.OpenURL(url)
	return s, nil, err
}

func startNativeExperiment([]string) bool                                            { return false }
func (*browser) openNativeFixture(*playerWindow, *nativePlayer, *nativeQualityState) {}
