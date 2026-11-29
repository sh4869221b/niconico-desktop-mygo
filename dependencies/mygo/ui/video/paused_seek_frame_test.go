package video

import (
	"testing"
	"time"
)

func TestPausedSeekFramePollsAcceptedSeekWithoutNotification(t *testing.T) {
	var p pausedSeekFrame
	now := time.Unix(1, 0)
	p.accepted(566*time.Second, now)
	if p.delay(now) != time.Second || p.polled(now) {
		t.Fatal("accepted seek did not schedule its first bounded poll")
	}
	p.transferred(int64(5 * time.Second / (100 * time.Nanosecond)))
	if !p.polled(now.Add(time.Second)) || p.delay(now.Add(time.Second)) != time.Second {
		t.Fatal("old picture ended polling for a new seek")
	}
	p.accepted(530*time.Second, now.Add(3*time.Second))
	p.transferred(int64(566 * time.Second / (100 * time.Nanosecond)))
	if p.delay(now.Add(3*time.Second)) != time.Second {
		t.Fatal("superseded target ended the current seek")
	}
	p.transferred(int64(530 * time.Second / (100 * time.Nanosecond)))
	if p.delay(now.Add(3*time.Second)) != 0 || p.polled(now.Add(4*time.Second)) {
		t.Fatal("target transfer left a poll armed")
	}
	p.accepted(530*time.Second, now)
	if p.polled(now.Add(pausedSeekFrameBudget+time.Second)) || p.delay(now.Add(pausedSeekFrameBudget+time.Second)) != 0 {
		t.Fatal("redraw exceeded the seek budget")
	}
	p.accepted(530*time.Second, now)
	p.cancel()
	if p.delay(now) != 0 || p.polled(now.Add(time.Second)) {
		t.Fatal("canceled seek requested a redraw")
	}
}
