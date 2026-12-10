//go:build mygo_experiment_mpv

package mpvfixture

// Result retains independent observations when only one gate succeeds.
type Result struct {
	GPU                                                                    GPUResult
	Case                                                                   string
	Stop                                                                   string
	SourceWidth, SourceHeight                                              int
	Width, Height                                                          int
	RenderWrites, RasterRequests                                           uint64
	FirstImagePresented, MarkerRed, MarkerBlue                             bool
	OverlayBuilds                                                          int
	VideoOut, AudioOut, Decoder                                            string
	AudioSamples                                                           int
	MinAudioMS, MaxAudioMS                                                 int64
	DurationKnown, PositionKnown, EOFKnown, EOF, ClosedAtStop, EngineError bool
	DurationMS, PositionMS                                                 int64
	EndEvents                                                              int
	EndData                                                                bool
	EndReason, EndError                                                    int32
	Released                                                               bool
}

func (r Result) PictureOK() bool {
	return r.SourceWidth == 160 && r.SourceHeight == 90 && r.Width == 160 && r.Height == 90 && r.RenderWrites >= 2 && r.RasterRequests == 0 &&
		r.FirstImagePresented && r.VideoOut == "libmpv" && r.MarkerRed && r.MarkerBlue && r.OverlayBuilds >= 2
}

func (r Result) ClockOK() bool {
	return r.AudioOut == "wasapi" && r.AudioSamples >= 2 && r.MinAudioMS >= -250 &&
		r.MinAudioMS < 1500 && r.MaxAudioMS-r.MinAudioMS >= 3000
}

func (r Result) EndClass() string {
	switch {
	case r.ClosedAtStop || r.Stop == "window-close":
		return "closed"
	case r.EngineError || r.EndData && (r.EndError < 0 || r.EndReason == 4):
		return "backend-error"
	case r.Stop != "terminal" || !r.PositionKnown || !r.DurationKnown || r.DurationMS < 11500 || r.DurationMS > 12500:
		return "unknown"
	case r.EndEvents > 0 && (!r.EndData || r.EndReason != 0):
		return "unknown"
	case !(r.EOFKnown && r.EOF || r.EndEvents > 0 && r.EndData && r.EndReason == 0):
		return "unknown"
	case r.PositionMS >= 11500 && r.PositionMS <= 12750:
		return "full-extent"
	case r.PositionMS >= 5500 && r.PositionMS <= 6750:
		return "half-extent"
	default:
		return "other-position"
	}
}

func (r Result) Pass() bool {
	want := "full-extent"
	if r.Case == Reset {
		want = "half-extent"
	}
	return ValidCase(r.Case) && r.Released && r.PictureOK() && r.ClockOK() && r.EndClass() == want &&
		r.Decoder != "" && r.MaxAudioMS >= r.PositionMS-1000 && r.MaxAudioMS <= r.PositionMS+1000
}
