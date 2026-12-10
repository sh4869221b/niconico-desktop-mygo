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

func (p MPVFixturePath) SameAdapterLUID() bool {
	return !p.ConsumerConflict && p.Selected.LUID != "" &&
		p.Selected.LUID == p.Producer.LUID && p.Producer.LUID == p.Consumer.LUID
}

func (p MPVFixturePath) AdapterKind() string {
	a := p.Selected
	switch {
	case a.LUID == "":
		return "unknown"
	case a.Vendor == 0x1414 && a.Device == 0x008c:
		// Microsoft's Basic Render Driver can be the primary adapter
		// without DXGI_ADAPTER_FLAG_SOFTWARE set.
		return "microsoft-basic-render"
	case a.Software:
		return "dxgi-software"
	default:
		return "driver-hardware-adapter"
	}
}

func (p MPVFixturePath) CommonClass() string {
	pre, post := p.BeforeSeek.Class(), p.AfterSeek.Class()
	if p.DecodeChanged || pre != post || p.BeforeSeek != p.AfterSeek {
		return "unknown"
	}
	return pre
}

// MPVEpochEvidence belongs exclusively to the generated discontinuity diagnostic.
type MPVEpochEvidence struct {
	Attempts, ReadBytes int
	Phases              [4]struct {
		Seen, PositionKnown bool
		WallMS, PositionMS  int64
		Decode              MPVDecodeSample
	}
}

func MPVEpochColor(bgra [4]byte) int {
	b, g, r := bgra[0], bgra[1], bgra[2]
	switch {
	case r > 160 && g < 90 && b < 90:
		return 0
	case b > 160 && g < 90 && r < 90:
		return 1
	case g > 160 && r < 90 && b < 90:
		return 2
	case r > 160 && g > 160 && b < 90:
		return 3
	}
	return -1
}
