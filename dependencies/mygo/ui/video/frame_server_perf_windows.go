//go:build (amd64 || arm64) && mygo_frameserver && mygo_mf_owned_fixture && mygo_mf_owned_perf && !mygo_measure58 && !mygo_measure60

package video

import (
	"time"

	"github.com/egoist/mygo/internal/mfownedperf"
)

// EnableOwnedFixtureMeasurement is for the single generated-video window.
// Call its cleanup after the window and worker have closed.
func EnableOwnedFixtureMeasurement(owner bool) (*mfownedperf.Recorder, func()) {
	return mfownedperf.Enable(owner), mfownedperf.Disable
}

func OwnedFixtureView(at time.Time) { mfownedperf.Done(mfownedperf.View, at, 0, true) }
func OwnedFixtureOverlay()          { mfownedperf.Done(mfownedperf.Overlay, mfownedperf.Stamp(), 0, true) }
