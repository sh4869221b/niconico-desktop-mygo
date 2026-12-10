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
	Adapter            *uint32
	NV12, ProofAll     bool
	TrimBeforeReadback bool
	SplitAudio         bool
	SimulatedAudio     bool
	Stats              *FFmpegFixtureCounters
	ObserveHardware    func(string)
	ObserveStartup     func(string)
	// VideoSeek selects a preverified loopback input for this fixture only.
	// Audio always uses the original input and origin.
	VideoSeek func(context.Context, time.Duration, string) (string, func(), time.Duration)
}

// A quality replacement creates a new player. Delay its split decoders
// until both readers from the previous window source have been reaped.
var ffmpegFixtureSplitGate = make(chan struct{}, 1)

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
	if options.SplitAudio {
		tools.split, tools.splitGate, tools.videoSeek = true, ffmpegFixtureSplitGate, options.VideoSeek
	}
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
			ordinal: ordinal, vendor: adapter.Vendor, device: adapter.Device, proofAll: options.ProofAll, trimBeforeReadback: options.TrimBeforeReadback,
			verified: func(at time.Duration) {
				if options.ObserveHardware != nil {
					options.ObserveHardware(fmt.Sprintf("adapter=%d vendor_device=%04x:%04x luid=%016x name=%q decoder=h264/d3d11va decoded_surface=d3d11 transfer=hwdownload:nv12 output=%s proof=%s at=%v",
						ordinal, adapter.Vendor, adapter.Device, adapter.LUID, adapter.Name, output, proof, at))
				}
			},
		}
	}
	open := openFFmpegWASAPI
	if options.SimulatedAudio {
		open = func(context.Context) (ffmpegAudio, error) { return &ffmpegFixtureAudio{}, nil }
	}
	e := newFFmpegEngine(ctx, input, tools, open)
	e.startup = options.ObserveStartup
	e.workers = &ffmpegWindowsWorkers
	return ui.NewEngineVideoPlayer(e), nil
}

// The fixture can run on Windows CI without an audio endpoint. The same
// playback worker still drains PCM through a 40 ms simulated endpoint.
type ffmpegFixtureAudio struct {
	started   time.Time
	elapsed   time.Duration
	submitted int64
}

func (a *ffmpegFixtureAudio) start() error { a.started = time.Now(); return nil }
func (a *ffmpegFixtureAudio) stop() error {
	_, _, a.elapsed, _ = a.status()
	a.started = time.Time{}
	return nil
}
func (a *ffmpegFixtureAudio) reset() error { a.elapsed, a.submitted = 0, 0; return nil }
func (a *ffmpegFixtureAudio) status() (int, int, time.Duration, error) {
	played := a.elapsed
	if !a.started.IsZero() {
		played += time.Since(a.started)
	}
	pending := int(max(0, a.submitted-int64(played)*ffmpegSampleRate/int64(time.Second)))
	return max(0, ffmpegSampleRate/25-pending), pending, played, nil
}
func (a *ffmpegFixtureAudio) write(pcm []byte, _ float64) error {
	a.submitted += int64(len(pcm) / ffmpegBlockAlign)
	return nil
}
func (*ffmpegFixtureAudio) close() {}
