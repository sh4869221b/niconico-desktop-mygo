//go:build mygo_experiment_mpv

package main

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo/ui/video"
)

const guestPublicID = "sm22327294"

type guestPlan struct{ Mode, Control string }

func parseGuestPlan(args []string) (guestPlan, bool, error) {
	var p guestPlan
	if len(args) == 0 || !strings.HasPrefix(args[0], "--libmpv-guest-eos") {
		return p, false, nil
	}
	if len(args) == 2 && args[0] == "--libmpv-guest-eos" || len(args) == 3 && args[0] == "--libmpv-guest-eos-control" && (args[2] == "control" || args[2] == "rewind") {
		if args[1] == "native" || args[1] == "mf" {
			p.Mode = args[1]
			if len(args) == 3 {
				p.Control = args[2]
			}
			return p, true, nil
		}
	}
	return p, true, errors.New("invalid guest diagnostic arguments")
}

type guestOpen func(context.Context, string, *http.Cookie, streamQuality) (nativeSource, error)

func guestSource(ctx context.Context, open guestOpen) (nativeSource, error) {
	src, err := open(ctx, guestPublicID, nil, qualityHigh)
	if err != nil {
		return nativeSource{}, errors.New("guest-playback-unavailable")
	}
	if src.watch.Video.ID != guestPublicID {
		return nativeSource{}, errors.New("asset-identity-unconfirmed")
	}
	// Only the original playback capabilities required by startHLS survive.
	// The recorder never sees the watch response or account data.
	return nativeSource{playlist: src.playlist, delivery: src.delivery}, nil
}

func startGuestRelay(ctx context.Context, p guestPlan, obs *hlsTerminalEvidence) (string, error) {
	var source nativeSource
	var synthetic eosOrigin
	var err error
	if p.Control == "" {
		request, done := context.WithTimeout(ctx, 25*time.Second)
		defer done()
		source, err = guestSource(request, nativeStreamQuality)
	} else {
		var exe string
		exe, err = os.Executable()
		if err == nil {
			synthetic, err = eosAssets(filepath.Join(filepath.Dir(exe), eosArchiveName), eosFixtureSHA, p.Control)
		}
		if err != nil {
			return "", errors.New("synthetic-input-unavailable")
		}
		source = nativeSource{playlist: "https://" + deliveryHost + "/master.m3u8"}
	}
	if err != nil {
		return "", err
	}
	local, _, err := startHLSWithHandler(ctx, source, func(relay *hlsRelay) http.Handler {
		if synthetic != nil {
			relay.client = &http.Client{Transport: synthetic}
		}
		return obs.wrap(relay)
	})
	if err != nil {
		return "", errors.New("loopback-unavailable")
	}
	return local, nil
}

type guestGraphics struct {
	Selected, Producer, Consumer                                  string
	Adapter, Capability, Decoder                                  string
	NativeWrites, OtherDecodeWrites, RasterRequests, MarkerProbes uint64
	ContainerMilliFPS                                             int64
	Changed, SameAdapter, NativeConfirmed                         bool
}

type guestReceipt struct {
	Backend, Input, RequestedQuality, ControlSHA256         string
	Stop, SetupStage, Finding                               string
	WallToDecisionMS, WallToReturnMS                        int64
	CursorAtDecisionMS, DeltaFromHistorical636079MS         *int64
	AppFirstPictureWallMS                                   *int64
	DecodedWidth, DecodedHeight                             int
	BackendDurationMS                                       int64
	WindowWidthDIP, WindowHeightDIP                         float32
	WindowChanged, PausedByUser, SeekIssued                 bool
	OverlayBuilds                                           int
	AppEnded, BackendError, EOFKnown, EOF, ClosedAtDecision bool
	Path                                                    guestGraphics
	WASAPI, AudioClockAdvanced                              bool
	Cleanup                                                 bool
	Clocks                                                  video.GuestEvidence
	Relay                                                   guestRelayView
	CanCompareIdentity, FullTransfers                       bool
}

func (r *guestReceipt) classify(p guestPlan) int {
	r.Finding = "unknown"
	if p.Control == "" && r.CursorAtDecisionMS != nil {
		r.DeltaFromHistorical636079MS = new(*r.CursorAtDecisionMS - 636079)
	}
	wantW, wantH, duration, segments := 640, 480, int64(1439200), 240
	if p.Control != "" {
		wantW, wantH, duration, segments = 1280, 720, 12000, 6
	}
	r.FullTransfers = len(r.Relay.Coverage) == 2 && !r.Relay.CoverageIncomplete && r.Relay.CoverageAmbiguous == 0 && r.Relay.CoverageUnmapped == 0 && r.Relay.InFlight == 0 && r.Relay.Cancelled == 0 && r.Relay.PartialOrFailed == 0 && r.Relay.HTTP4xx == 0 && r.Relay.HTTP5xx == 0
	knownMedia := len(r.Relay.Declarations) == 2
	var audio, vid bool
	for _, d := range r.Relay.Declarations {
		knownMedia = knownMedia && d.EndList && d.DurationOK && d.Segments == segments && d.DurationMS >= duration-1000 && d.DurationMS <= duration+1000
		if p.Control == "" && d.Sequence != 1 {
			knownMedia = false
		}
		audio = audio || d.Track == "audio"
		vid = vid || d.Track == "video"
	}
	if p.Control == "" {
		knownMedia = knownMedia && audio && vid
	}
	for _, c := range r.Relay.Coverage {
		r.FullTransfers = r.FullTransfers && !c.Changed && c.Listed == segments && c.CompleteDistinct == segments
	}
	r.CanCompareIdentity = knownMedia && r.DecodedWidth == wantW && r.DecodedHeight == wantH && r.BackendDurationMS >= duration-1000 && r.BackendDurationMS <= duration+1000
	if !r.CanCompareIdentity || r.AppFirstPictureWallMS == nil || r.CursorAtDecisionMS == nil || r.PausedByUser || r.SeekIssued || r.BackendError || r.ClosedAtDecision || !r.Cleanup {
		return 1
	}
	if p.Mode == "native" {
		if !r.Path.NativeConfirmed || !r.WASAPI || !r.AudioClockAdvanced || r.OverlayBuilds == 0 || r.Clocks.QueueLost || r.Clocks.AnyUncleanEnd ||
			r.Clocks.ReaderReplies == 0 || r.Clocks.Now.Output.FreshOffers == 0 || r.Clocks.Now.Output.FreshHandoffs == 0 {
			return 1
		}
		if r.Clocks.EndEvents > 0 && (r.Clocks.EndReason == nil || r.Clocks.EndError == nil || *r.Clocks.EndReason != 0 || *r.Clocks.EndError != 0) {
			return 1
		}
	}
	if p.Control == "" && r.Stop == "crossed-660" && *r.CursorAtDecisionMS >= 660000 {
		r.Finding = "cursor-crossed-660"
		return 0
	}
	if r.Stop != "terminal" {
		return 1
	}
	if p.Mode == "mf" {
		if !r.AppEnded {
			return 1
		}
	} else if !(r.EOFKnown && r.EOF || r.Clocks.EndEvents > 0 && r.Clocks.EndReason != nil && *r.Clocks.EndReason == 0) {
		return 1
	}
	if p.Control != "" {
		if !r.FullTransfers {
			return 1
		}
		if p.Control == "control" && *r.CursorAtDecisionMS >= 11500 && *r.CursorAtDecisionMS <= 12650 {
			r.Finding = "control-twelve-second-cursor"
			return 0
		}
		if p.Control == "rewind" && *r.CursorAtDecisionMS >= 5500 && *r.CursorAtDecisionMS <= 6650 {
			r.Finding = "control-short-cursor"
			return 3
		}
		return 1
	}
	if *r.CursorAtDecisionMS < 660000 {
		r.Finding = "observed-early-terminal"
		return 3
	}
	return 1
}
