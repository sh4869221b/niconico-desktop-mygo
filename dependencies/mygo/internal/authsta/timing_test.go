package authsta

import (
	"reflect"
	"testing"
)

func TestTimingEmitsCompletedMonotonicIntervals(t *testing.T) {
	var now int64
	timing := NewTiming(func() int64 { return now })

	invalidStart := timing.Begin(Snapshot)
	now = 100
	invalidStart()

	finishSetup := timing.Begin(Setup)
	startCookie := make(chan struct{})
	nativeDone := make(chan struct{})
	go func() {
		<-startCookie
		now = 150
		finishSetup()
		now = 151
		finishRead := timing.Begin(CookieRead)
		now = 175
		finishRead()
		now = 176
		finishTeardown := timing.Begin(Teardown)
		now = 180
		finishTeardown()
		close(nativeDone)
	}()
	close(startCookie)
	<-nativeDone

	finishHTTP := timing.Begin(HTTP)
	now = 179
	finishHTTP()
	// A dropped dispatch never calls its completion hook.
	timing.Begin(UIQueue)
	(*Timing)(nil).Begin(UIApply)()

	var got [][3]int64
	timing.Intervals(func(phase int, start, end int64) {
		got = append(got, [3]int64{int64(phase), start, end})
	})
	want := [][3]int64{{Setup, 100, 150}, {CookieRead, 151, 175}, {Teardown, 176, 180}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("intervals = %v, want %v", got, want)
	}
}
