//go:build !mygo_libvlc || (!windows && !linux) || (!amd64 && !arm64)

package main

import (
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/video"
)

func openNativePlayback(url string) (*ui.VideoPlayer, error) { return video.OpenURL(url) }
func nativeDecoderName() string                              { return "Windows の動画再生機能" }
func playbackFixture([]string) (func(), error)               { return nil, nil }
func waitNativePlayback()                                    {}
