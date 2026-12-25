package main

import (
	"runtime"
	"testing"
	"testing/synctest"
)

// headlessSynctest isolates application timers from the time spent rasterizing test frames.
func headlessSynctest(t *testing.T, test func(*testing.T)) {
	t.Helper()
	// MyGo's raster workers are process-wide. Do not start persistent helpers
	// inside the isolated clock used by these tests.
	previous := runtime.GOMAXPROCS(1)
	defer runtime.GOMAXPROCS(previous)
	synctest.Test(t, test)
}
