//go:build !mygo_compare_native_ui || !mygo_mf_stall_observer || mygo_mf_stall_fixture

package main

import (
	"github.com/egoist/mygo/ui"
	"time"
)

type nativeGuestRun struct{}

func (*browser) configureNativeGuest([]string) error { return nil }
func (*browser) waitForNativeGuestGUI()              {}
func (*browser) startNativeGuestGUI()                {}
func (*browser) playNativeGuestDetail(screenRoute)   {}
func (*browser) finishNativeGuest(error) error       { return nil }
func (*browser) observeNativeGuestPlayback(*playerWindow, *nativePlayer, *ui.Context, time.Duration, bool) {
}

func nativeComparisonUIEnabled() bool { return false }
