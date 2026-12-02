//go:build mygo_frameserver

package video

import (
	"math"
	"testing"
	"time"
)

func TestFrameServerStartRecoversAfterRestoreHasNoSeekedEvent(t *testing.T) {
	// The first tick was consumed during preroll, when the clock had
	// already moved. Restoring the requested position produces no event
	// and no new tick until the paused frame step can run.
	for _, target := range []time.Duration{0, 2 * time.Second} {
		t.Run(target.String(), func(t *testing.T) {
			clock := target.Seconds()
			pts := int64(target / (100 * time.Nanosecond))
			start := mfStart{target: target, phase: startSeeking, prerolled: true}
			transfers := 0
			transfer := func() bool { transfers++; return true }
			if start.acceptPicture(clock+0.05, pts, transfer) || transfers != 0 {
				t.Fatal("accepted a picture while the preroll clock was displaced")
			}
			if start.settleSeek(true, false, mfStartClockMatches(target, clock)) ||
				start.settleSeek(false, false, mfStartClockMatches(target, clock+0.05)) ||
				start.settleSeek(false, false, mfStartClockMatches(target, math.NaN())) ||
				start.phase != startSeeking {
				t.Fatal("advanced before the engine stopped seeking at the requested clock")
			}
			if !start.settleSeek(false, false, mfStartClockMatches(target, clock)) || start.phase != startPaused {
				t.Fatal("an unreported completed restore blocked the paused frame step")
			}
			if start.acceptPicture(clock, pts+2_000_000, transfer) || transfers != 0 {
				t.Fatal("transferred a stale picture")
			}
			if !start.acceptPicture(clock, pts, transfer) || start.phase != startReady || transfers != 1 {
				t.Fatal("the new paused target picture did not complete startup")
			}
		})
	}
}
