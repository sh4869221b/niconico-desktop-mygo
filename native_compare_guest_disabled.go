//go:build !mygo_compare_native_ui

package main

import "time"

type nativeGuestRun struct{}

func (*browser) configureNativeGuest([]string) error          { return nil }
func (*browser) waitForNativeGuestGUI()                       {}
func (*browser) startNativeGuestGUI()                         {}
func (*browser) playNativeGuestDetail(screenRoute)            {}
func (*browser) finishNativeGuest(error) error                { return nil }
func (*browser) enableNativeGuestTerminal(*nativePlayer) bool { return false }
func (*browser) observeNativeGuestPlayback(*playerWindow, *nativePlayer, time.Duration, time.Duration, bool) {
}
