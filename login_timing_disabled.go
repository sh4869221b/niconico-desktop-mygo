//go:build !windows || !mygo_mf_threadtime

package main

import "time"

func configureLoginTiming() error    { return nil }
func finishLoginTiming() error       { return nil }
func loginWatchDelay() time.Duration { return 0 }
func markLogin(uint64, uint8) uint64 { return 0 }

func deferPeriodicLogin() bool { return false }
