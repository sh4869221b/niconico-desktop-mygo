//go:build mygo_ffmpeg_gpu && (amd64 || arm64)

package video

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/egoist/mygo/internal/gpu/d3d11/device"
	"github.com/egoist/mygo/ui"
)

type FFmpegFixtureOptions struct {
	Adapter         *uint32
	NV12, ProofAll  bool
	Stats           *FFmpegFixtureCounters
	ObserveHardware func(string)
	ObserveStartup  func(string)
}

// OpenFFmpegFixture is linked only by the synthetic Windows fixture.
func OpenFFmpegFixture(ctx context.Context, input, executable string, options FFmpegFixtureOptions) (*ui.VideoPlayer, error) {
	if !isFFmpegLoopback(input) {
		return nil, errors.New("FFmpeg fixture needs an HTTP relay on 127.0.0.1")
	}
	tools, err := installedFFmpegTools(executable)
	if err != nil {
		return nil, err
	}
	tools.nv12, tools.stats = options.NV12, options.Stats
	if options.Adapter != nil {
		ordinal := *options.Adapter
		adapter, err := device.FixtureAdapterAt(ordinal)
		if err != nil {
			return nil, fmt.Errorf("%w %v", errFFmpegGPUNeeded, err)
		}
		if adapter.Software {
			return nil, fmt.Errorf("%w adapter %d is software", errFFmpegGPUNeeded, ordinal)
		}
		output, proof := "avi:cpu-bgra", "first"
		if options.NV12 {
			output = "avi:cpu-nv12"
		}
		if options.ProofAll {
			proof = "all"
		}
		tools.gpu = &ffmpegGPUDiagnostic{
			ordinal: ordinal, vendor: adapter.Vendor, device: adapter.Device, proofAll: options.ProofAll,
			verified: func(at time.Duration) {
				if options.ObserveHardware != nil {
					options.ObserveHardware(fmt.Sprintf("adapter=%d vendor_device=%04x:%04x luid=%016x name=%q decoder=h264/d3d11va decoded_surface=d3d11 transfer=hwdownload:nv12 output=%s proof=%s at=%v",
						ordinal, adapter.Vendor, adapter.Device, adapter.LUID, adapter.Name, output, proof, at))
				}
			},
		}
	}
	e := newFFmpegEngine(ctx, input, tools, openFFmpegWASAPI)
	e.startup = options.ObserveStartup
	e.workers = &ffmpegWindowsWorkers
	return ui.NewEngineVideoPlayer(e), nil
}
