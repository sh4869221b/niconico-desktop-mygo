//go:build !windows || !amd64 || !mygo_mfgpudiag || mygo_measure58 || mygo_measure60

package main

import (
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/video"
	"time"
)

func configureMFGPUReal(_ []string, initial string) (string, error) { return initial, nil }
func (*browser) mfGPURealWaitForGUI()                               {}
func (*browser) mfGPURealPlayDetail(screenRoute)                    {}
func (*browser) mfGPURealAttempt(*playerWindow, *nativePlayer, screenRoute, *nativeQualityState) bool {
	return true
}
func openNativePlayerRelay(_ *nativePlayer, _ *hlsRelay, local string, _ bool) (*ui.VideoPlayer, error) {
	return video.OpenURL(local)
}
func observeMFGPURealView(*nativePlayer, *ui.Context, ui.Element, time.Duration, bool) {
}
func observeMFGPURealPaint(*nativePlayer, ui.Element, string) {}
func mfGPURealInterruption(*nativePlayer, string)             {}
func finishMFGPUReal(err error) error                         { return err }
