//go:build mygo_experiment_mpv

package mpvfixture

import "github.com/egoist/mygo/ui/video"

const CommonGPU = "common-720p60-seek"

// The app sets exactly one hwdec option; mpv may internally fall back. Only
// the measurements below determine success for the selected arm.
func GPUOption(mode string) (string, bool) {
	switch mode {
	case "native":
		return "d3d11va", true
	case "copyback":
		return "d3d11va-copy", true
	case "software":
		return "no", true
	default:
		return "", false
	}
}

type GPUResult struct {
	HeldFlash                          bool
	Requested, AssetSHA256, SetupStage string
	Path                               video.MPVFixturePath
	OverlayAfterSeek                   int
}

func (r Result) CommonPictureOK() bool {
	p := r.GPU.Path
	return r.Case == CommonGPU && len(r.GPU.AssetSHA256) == 64 && r.SourceWidth == 1280 && r.SourceHeight == 720 &&
		r.Width == 1280 && r.Height == 720 && p.ContainerFPS >= 59.99 && p.ContainerFPS <= 60.01 &&
		r.VideoOut == "libmpv" && r.RenderWrites > 2 && r.FirstImagePresented && r.OverlayBuilds >= 2 &&
		r.RasterRequests == 0 && p.Consumer.LUID != "" && !p.ConsumerConflict &&
		p.Maroon && p.Flash && p.MaroonAfterSeek && r.GPU.HeldFlash && p.ProbeReadBytes >= 12 && p.ProbeReadBytes <= 4*p.ProbeAttempts && p.ProbeAttempts <= 48 &&
		p.SeekIssued && p.SeekConfirmed && p.SeekConfirmedMS >= 12000 && p.SeekConfirmedMS <= 12100 && r.GPU.OverlayAfterSeek > 0
}

func (r Result) CommonEndOK() bool {
	return r.Released && !r.ClosedAtStop && !r.EngineError && r.Stop == "terminal" && r.DurationKnown && r.PositionKnown &&
		r.DurationMS >= 19500 && r.DurationMS <= 20500 && r.PositionMS >= 19500 && r.PositionMS <= 20750 &&
		(r.EndEvents == 0 || r.EndData && r.EndError == 0 && r.EndReason == 0) &&
		(r.EOFKnown && r.EOF || r.EndEvents > 0 && r.EndData && r.EndReason == 0)
}

// PathQualification separates a renderer texture from the decoder memory that
// reached libmpv. Native decode adapter provenance is guaranteed by the pinned
// render API for d3d11va only. Copyback's decoding adapter is not reported.
type PathQualification struct {
	SelectedAdapterKind                                                     string
	SameAdapterLUID                                                         bool
	ObservedClass, RenderInput, FullFrameCPUPath, DecodeAdapterLUID         string
	SameHardwareAdapter, HardwareDecoderReported, SelectedGPUDecodeVerified bool
	NativeGPUOK, ModePassed, WASAPIClockOK                                  bool
}

func (r Result) QualifyGPU() PathQualification {
	p := r.GPU.Path
	q := PathQualification{
		ObservedClass:       p.CommonClass(),
		RenderInput:         "unknown",
		FullFrameCPUPath:    "unknown",
		SameAdapterLUID:     p.SameAdapterLUID(),
		SelectedAdapterKind: p.AdapterKind(),
		WASAPIClockOK:       r.ClockOK(),
	}
	q.SameHardwareAdapter = q.SameAdapterLUID && p.Selected == p.Producer && p.Producer == p.Consumer &&
		q.SelectedAdapterKind == "driver-hardware-adapter"
	if p.Consumer.LUID != "" && !p.ConsumerConflict && r.RenderWrites > 0 {
		q.RenderInput = "shared-D3D11-BGRA8-texture"
	}
	switch q.ObservedClass {
	case "native-d3d11va":
		q.HardwareDecoderReported = true
		if q.SameHardwareAdapter && p.H264NV12Capability == "supported" && q.RenderInput != "unknown" && r.RasterRequests == 0 {
			q.FullFrameCPUPath = "no-host-frame-on-observed-path"
			q.DecodeAdapterLUID = p.Producer.LUID
			q.SelectedGPUDecodeVerified = true
		}
	case "d3d11va-copyback":
		q.FullFrameCPUPath = "download-and-upload"
		// The driver selected by mpv's copyback device is not identified.
		// hwdec-current is recorded, but never attests native device identity.
		q.HardwareDecoderReported = true
	case "software":
		q.FullFrameCPUPath = "system-memory-decode-and-upload"
	}
	play := r.CommonPictureOK() && r.CommonEndOK()
	q.NativeGPUOK = play && q.SelectedGPUDecodeVerified
	switch r.GPU.Requested {
	case "native":
		q.ModePassed = q.NativeGPUOK
	case "copyback":
		q.ModePassed = play && q.ObservedClass == "d3d11va-copyback" && q.SameHardwareAdapter
	case "software":
		q.ModePassed = play && q.ObservedClass == "software"
	}
	return q
}
