//go:build mygo_ffmpeg_gpu && (amd64 || arm64)

package video

import (
	"context"
	"fmt"
	"time"

	"github.com/egoist/mygo/internal/gpu/d3d11/device"
	"github.com/egoist/mygo/ui"
)

// OpenFFmpegD3D11Fixture is linked only by the synthetic Windows fixture.
func OpenFFmpegD3D11Fixture(ctx context.Context, input, executable string, ordinal uint32, observed func(string)) (*ui.VideoPlayer, error) {
	if !isFFmpegLoopback(input) {
		return nil, errFFmpegGPUNeeded
	}
	tools, err := installedFFmpegTools(executable)
	if err != nil {
		return nil, err
	}
	adapter, err := device.FixtureAdapterAt(ordinal)
	if err != nil {
		return nil, fmt.Errorf("%w %v", errFFmpegGPUNeeded, err)
	}
	if adapter.Software {
		return nil, fmt.Errorf("%w adapter %d is software", errFFmpegGPUNeeded, ordinal)
	}
	tools.gpu = &ffmpegGPUDiagnostic{
		ordinal: ordinal, vendor: adapter.Vendor, device: adapter.Device,
		verified: func(at time.Duration) {
			observed(fmt.Sprintf("adapter=%d vendor_device=%04x:%04x luid=%016x name=%q decoder=h264/d3d11va decoded_surface=d3d11 transfer=hwdownload:nv12 output=avi:cpu-bgra at=%v",
				ordinal, adapter.Vendor, adapter.Device, adapter.LUID, adapter.Name, at))
		},
	}
	e := newFFmpegEngine(ctx, input, tools, openFFmpegWASAPI)
	e.workers = &ffmpegWindowsWorkers
	return ui.NewEngineVideoPlayer(e), nil
}
