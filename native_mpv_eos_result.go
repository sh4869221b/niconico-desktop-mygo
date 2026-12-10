//go:build mygo_experiment_mpv

package main

import (
	"github.com/egoist/mygo/ui/video"
	"github.com/sh4869221b/niconico-desktop-mygo/internal/mpvfixture"
)

type eosReceipt struct {
	mpvfixture.Result
	Epochs                                                video.MPVEpochEvidence
	StartToTerminalKnown                                  bool
	FirstPictureToTerminalMS                              int64
	EOFCursor, PlaybackGate                               string
	AllPhasesRendered, NativeGPUAndOverlay, WASAPIClockOK bool
}

func (r *eosReceipt) classify() {
	r.EOFCursor, r.PlaybackGate = "unknown", "unknown"
	p := r.GPU.Path
	ph := r.Epochs.Phases
	r.AllPhasesRendered = true
	last := int64(-1)
	for _, m := range ph {
		if !m.Seen || m.WallMS <= last {
			r.AllPhasesRendered = false
		}
		last = m.WallMS
	}
	// Decoder evidence is sampled on distinct, released coloured writes.
	// Qualify early phases even if later content is never observed.
	r.NativeGPUAndOverlay = p.SameAdapterLUID() && p.Selected == p.Producer && p.Selected == p.Consumer &&
		p.AdapterKind() == "driver-hardware-adapter" && p.H264NV12Capability == "supported" && !p.DecodeChanged &&
		r.Decoder == "d3d11va" && r.VideoOut == "libmpv" && r.RasterRequests == 0 && r.FirstImagePresented &&
		r.SourceWidth == 1280 && r.SourceHeight == 720 && r.Width == 1280 && r.Height == 720 && r.OverlayBuilds > 0 &&
		r.Epochs.Attempts > 0 && r.Epochs.Attempts <= 64 && r.Epochs.ReadBytes >= 8 && r.Epochs.ReadBytes <= 4*r.Epochs.Attempts &&
		ph[0].Seen && ph[1].Seen && ph[0].WallMS < ph[1].WallMS &&
		ph[0].Decode.Class() == "native-d3d11va" && ph[1].Decode == ph[0].Decode
	for _, m := range ph {
		if m.Seen && m.Decode != ph[0].Decode {
			r.NativeGPUAndOverlay = false
		}
	}
	r.WASAPIClockOK = r.ClockOK() && r.MaxAudioMS >= r.PositionMS-1000 && r.MaxAudioMS <= r.PositionMS+1000
	if !eosCase(r.Case) || r.Stop != "terminal" || !r.Released || r.ClosedAtStop || r.EngineError ||
		!r.PositionKnown || !r.DurationKnown || !r.StartToTerminalKnown ||
		!(r.EOFKnown && r.EOF || r.EndEvents > 0 && r.EndData && r.EndReason == 0 && r.EndError == 0) ||
		r.EndEvents > 0 && (!r.EndData || r.EndReason != 0 || r.EndError != 0) {
		return
	}
	wantDecl := int64(12000)
	if r.Case == "declaration" {
		wantDecl = 24000
	}
	if r.DurationMS < wantDecl-400 || r.DurationMS > wantDecl+400 {
		return
	}
	switch {
	case r.PositionMS >= 5500 && r.PositionMS <= 6650:
		r.EOFCursor = "six-second-cursor"
	case r.PositionMS >= 11500 && r.PositionMS <= 12650:
		r.EOFCursor = "twelve-second-cursor"
	default:
		r.EOFCursor = "other-cursor"
	}
	if !r.NativeGPUAndOverlay || !r.WASAPIClockOK {
		return
	}
	if r.Case == "rewind" && r.EOFCursor == "six-second-cursor" {
		r.PlaybackGate = "early-cursor-reproduced"
		return
	}
	// Require content in all four phases and the measured playback wall span.
	// No deadline or declared playlist duration can substitute for player EOF.
	if r.EOFCursor == "twelve-second-cursor" && r.AllPhasesRendered && r.FirstPictureToTerminalMS >= 11000 && r.FirstPictureToTerminalMS <= 13500 {
		r.PlaybackGate = "twelve-second-media-observed"
	}
}
