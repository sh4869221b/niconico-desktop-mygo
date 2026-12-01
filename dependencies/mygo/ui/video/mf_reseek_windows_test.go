//go:build windows && (amd64 || arm64)

package video

import (
	"runtime"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

func TestMediaFoundationRetryKeepsOriginalPausedSeekPolls(t *testing.T) {
	if err := loadMediaFoundation(); err != nil {
		t.Fatal(err)
	}
	calls := 0
	methods := [engineSetCurrentTime + 1]uintptr{
		engineSetCurrentTime: syscall.NewCallback(func(_, _ uintptr) uintptr {
			calls++
			return 0
		}),
	}
	obj := &struct{ vtable *uintptr }{&methods[0]}
	var pin runtime.Pinner
	pin.Pin(obj)
	defer pin.Unpin()
	e := mfEngine{engine: uintptr(unsafe.Pointer(obj))}

	const target = 20 * time.Second
	now := time.Unix(1, 0)
	e.pausedSeek.accepted(target, now)
	e.pausedSeek.polled(now.Add(pausedSeekFrameInterval))
	original := e.pausedSeek

	// Frame uses seekAt for its ARM64 retry once the step finishes.
	e.seekAt(target, false)
	if calls != 1 || e.pausedSeek != original {
		t.Fatalf("retry made %d calls and changed paused seek polling: %+v, want %+v", calls, e.pausedSeek, original)
	}
	if !e.pausedSeek.polled(original.next) {
		t.Fatal("no poll armed to transfer the retried frame")
	}
	e.seek(target+time.Second, false)
	if calls != 2 || e.pausedSeek != (pausedSeekFrame{}) {
		t.Fatal("a new ordinary seek did not cancel the old paused seek")
	}
}
