package video

import "time"

const pausedSeekFrameInterval = time.Second
const pausedSeekFrameBudget = 24 * time.Second
const pausedSeekFrameTolerance = int64(500 * time.Millisecond / (100 * time.Nanosecond))

// A single request on the UI thread. Every new seek replaces this state;
// it never runs a separate timer or issues a playback command.
type pausedSeekFrame struct {
	target      int64 // Media Foundation PTS units of 100 ns
	next, until time.Time
}

func (p *pausedSeekFrame) accepted(target time.Duration, now time.Time) {
	*p = pausedSeekFrame{target: int64(target / (100 * time.Nanosecond)), next: now.Add(pausedSeekFrameInterval), until: now.Add(pausedSeekFrameBudget)}
}

func (p *pausedSeekFrame) cancel() { *p = pausedSeekFrame{} }

func (p *pausedSeekFrame) transferred(pts int64) {
	if !p.until.IsZero() && pts >= 0 && pts >= p.target-pausedSeekFrameTolerance && pts <= p.target+pausedSeekFrameTolerance {
		p.cancel()
	}
}

// polled lets notifications and ordinary redraws satisfy a due poll too.
func (p *pausedSeekFrame) polled(now time.Time) bool {
	if p.until.IsZero() || now.Before(p.next) {
		return false
	}
	due := !now.After(p.until)
	if now.Before(p.until) {
		p.next = now.Add(pausedSeekFrameInterval)
		if p.next.After(p.until) {
			p.next = p.until
		}
	} else {
		p.cancel()
	}
	return due
}

func (p *pausedSeekFrame) delay(now time.Time) time.Duration {
	if p.until.IsZero() || !now.Before(p.until) {
		return 0
	}
	return p.next.Sub(now)
}
