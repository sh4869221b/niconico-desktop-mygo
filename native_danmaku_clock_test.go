//go:build !windows

package main

import (
	"testing"
	"time"
)

func replayClock(testing.TB) func() time.Duration {
	start := time.Now()
	return func() time.Duration { return time.Since(start) }
}
