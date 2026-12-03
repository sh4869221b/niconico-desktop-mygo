//go:build amd64 && mygo_mfgpudiag && !mygo_measure58 && !mygo_measure60

package video

import (
	"github.com/egoist/mygo/internal/mfownedperf"
)

func EnableMFGPUStats() (*mfownedperf.Recorder, func()) {
	return mfownedperf.Enable(), mfownedperf.Disable
}
func MFGPUView()    { mfownedperf.Mark(mfownedperf.View) }
func MFGPUOverlay() { mfownedperf.Mark(mfownedperf.Overlay) }

type MFGPUStats = mfownedperf.Recorder
type MFGPUStatsSummary = mfownedperf.Summary

func EnableMFGPURealStats() (*MFGPUStats, func()) {
	return mfownedperf.EnableReal(), mfownedperf.Disable
}
