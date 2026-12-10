//go:build mygo_experiment_mpv

package video

import "github.com/egoist/mygo/internal/gpu/d3d11/device"

type MPVFixtureAdapter = device.MPVAdapter

// All strings here come from finite libmpv output properties on generated media.
// DecoderFormat is the actual decoder output, VOFormat is the frame arriving at
// the output driver. Neither is the BGRA application render target.
type MPVDecodeSample struct {
	HWDec, Codec, DecoderName, DecoderFormat, BackingFormat, VOFormat string
}

func (s MPVDecodeSample) Class() string {
	if s.Codec != "h264" || s.DecoderName == "" {
		return "unknown"
	}
	switch {
	case s.HWDec == "d3d11va" && s.DecoderFormat == "d3d11" && s.VOFormat == "d3d11" && s.BackingFormat == "nv12":
		return "native-d3d11va"
	case s.HWDec == "d3d11va-copy" && host420(s.DecoderFormat) && host420(s.VOFormat):
		return "d3d11va-copyback"
	case s.HWDec == "no" && host420(s.DecoderFormat) && host420(s.VOFormat):
		return "software"
	default:
		return "unknown"
	}
}

func host420(s string) bool { return s == "nv12" || s == "yuv420p" }

type MPVFixturePath struct {
	H264NV12Capability                  string
	Selected, Producer, Consumer        MPVFixtureAdapter
	ConsumerConflict, DecodeChanged     bool
	BeforeSeek, AfterSeek, LastObserved MPVDecodeSample
	// A successful single-texel Map reads four bytes. RasterRequests counts
	// full-frame CPU fallback attempts separately in the application receipt.
	ProbeAttempts, ProbeReadBytes                 uint64
	SeekIssued, SeekConfirmed                     bool
	SeekConfirmedMS                               int64
	Maroon, Flash, MaroonAfterSeek, BackendPaused bool
	ContainerFPS                                  float64
}

func (p MPVFixturePath) HardwareAdaptersMatch() bool {
	return !p.ConsumerConflict && p.Selected.LUID != "" && !p.Selected.Software &&
		p.Selected == p.Producer && p.Producer == p.Consumer
}

func (p MPVFixturePath) CommonClass() string {
	pre, post := p.BeforeSeek.Class(), p.AfterSeek.Class()
	if p.DecodeChanged || pre != post || p.BeforeSeek != p.AfterSeek {
		return "unknown"
	}
	return pre
}
