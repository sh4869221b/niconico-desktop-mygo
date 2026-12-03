//go:build mygo_compare_native_ui && mygo_mf_stall_observer && !mygo_mf_stall_fixture

package main

import (
	"time"

	"github.com/egoist/mygo/mfstall"
	"github.com/egoist/mygo/ui"
)

type guestEffects struct {
	ClientDIP       [2]float32 `json:"first_warm_client_dip"`
	ReducedMotion   bool       `json:"os_reduced_motion_at_entry"`
	Samples         int        `json:"samples"`
	GeometryChanges int        `json:"changed_client_samples"`
	InvalidGeometry int        `json:"invalid_client_samples"`
	Hidden          int        `json:"hidden_samples"`
	Inactive        int        `json:"inactive_samples"`
	Paused          int        `json:"paused_samples"`
	Buffering       int        `json:"buffering_samples"`
	CommentsUnready int        `json:"comment_surface_unready_samples"`
	MotionChanges   int        `json:"reduced_motion_changed_samples"`
}

func (e *guestEffects) observe(c *ui.Context, n *nativePlayer) {
	w, h := c.Size()
	size := [2]float32{w, h}
	reduced := c.Preferences().ReduceMotion
	valid := w > 0 && w < 100000 && h > 0 && h < 100000
	if !valid {
		e.InvalidGeometry++
	}
	if e.Samples == 0 {
		if valid {
			e.ClientDIP = size
		}
		e.ReducedMotion = reduced
	} else {
		if valid && e.ClientDIP != size {
			e.GeometryChanges++
		}
		if reduced != e.ReducedMotion {
			e.MotionChanges++
		}
	}
	e.Samples++
	if c.WindowHidden() {
		e.Hidden++
	}
	if !c.WindowActive() {
		e.Inactive++
	}
	if n.stream.Paused() {
		e.Paused++
	}
	if n.stream.Buffering() {
		e.Buffering++
	}
	if !n.showComments || n.hideCommentPanel || n.follow.manual || !n.follow.positioned ||
		n.commentsLoading || n.commentsFailed || len(n.comments) == 0 {
		e.CommentsUnready++
	}
}

type guestGap struct {
	Channel    string               `json:"channel"`
	FromNS     int64                `json:"from_ns"`
	ToNS       int64                `json:"to_ns"`
	Signature  string               `json:"signature"`
	ViewGap    bool                 `json:"view_gap_overlaps"`
	OverlayGap bool                 `json:"overlay_gap_overlaps"`
	AppClock   string               `json:"confirmed_app_clock"`
	Buffer     string               `json:"buffering_near_gap"`
	Danmaku    *mfstall.NearDanmaku `json:"nearby_danmaku,omitempty"`
}

type mfGuestReport struct {
	Schema      string              `json:"schema"`
	Eligible    bool                `json:"eligible_for_long_window"`
	Reasons     []string            `json:"invalidity_reasons"`
	VideoSize   [2]int              `json:"video_size_px"`
	Effects     guestEffects        `json:"warm_effects"`
	Measurement mfstall.GuestReport `json:"measurement"`
	Gaps        []guestGap          `json:"warm_gaps"`
}

func buildMFGuestReport(report mfstall.GuestReport, effects guestEffects, size [2]int, reason string, clean bool) mfGuestReport {
	r := buildMFPlaybackReport(report, effects, size, [2]int{640, 480}, reason, clean)
	r.Schema = "mygo-mf-guest-long-v2"
	return r
}

func buildMFPlaybackReport(report mfstall.GuestReport, effects guestEffects, size, expectedSize [2]int, reason string, clean bool) mfGuestReport {
	r := mfGuestReport{VideoSize: size, Effects: effects, Measurement: report}
	warm := report.Warm
	switch {
	case !clean || reason != "app-position-at-12m" || report.WarmEntry == nil || report.WarmExit == nil:
		r.Reasons = append(r.Reasons, "incomplete-window")
	default:
		start, end := mfstall.WarmStart.Milliseconds(), mfstall.WarmEnd.Milliseconds()
		if report.WarmEntry.PositionMS < start || report.WarmEntry.PositionMS > start+250 ||
			report.WarmExit.PositionMS < end || report.WarmExit.PositionMS > end+250 {
			r.Reasons = append(r.Reasons, "phase-boundary-overshoot")
		}
	}
	if !report.RendererIdentified || report.ScopeIncomplete ||
		warm.Stages["dxgi-present"].SOK < 2 || warm.Stages["native-view"].Calls < 2 ||
		warm.Stages["overlay-scene"].Calls < 2 || warm.WriterAttempts < 2 ||
		report.Startup.Stages["first-presented"].Calls != 1 {
		r.Reasons = append(r.Reasons, "missing-player-scope")
	}
	if warm.EventOmitted != 0 || warm.WriterOmitted != 0 || warm.ClockOmitted != 0 ||
		warm.Buffer.Omitted != 0 || warm.ActivityOmitted != 0 ||
		warm.Stages["dxgi-present"].OutOfOrder != 0 || warm.InFlight != 0 {
		r.Reasons = append(r.Reasons, "incomplete-interval-evidence")
	}
	if report.WarmEntry != nil && report.WarmExit != nil {
		for _, stage := range [...]string{"dxgi-present", "native-view", "overlay-scene"} {
			data := warm.Stages[stage]
			if data.FirstSOKNS > report.WarmEntry.AtNS+int64(time.Second) ||
				data.LastSOKNS < report.WarmExit.AtNS-int64(time.Second) {
				r.Reasons = append(r.Reasons, "incomplete-phase-edge-coverage")
				break
			}
		}
	}
	if warm.Clock.Rewinds != 0 || warm.Stages["seek"].Calls != 0 || warm.Injected != 0 ||
		report.Startup.Stages["seek"].Calls != 0 || report.LeadIn.Stages["seek"].Calls != 0 {
		r.Reasons = append(r.Reasons, "clock-rewind-control-or-injection")
	}
	if size != expectedSize || effects.Samples < 2 || effects.Hidden != 0 || effects.Inactive != 0 ||
		effects.Paused != 0 || effects.CommentsUnready != 0 || effects.GeometryChanges != 0 ||
		effects.InvalidGeometry != 0 || effects.MotionChanges != 0 {
		r.Reasons = append(r.Reasons, "playback-or-view-conditions-changed")
	}
	r.Eligible = len(r.Reasons) == 0
	if warm.Flight != nil && !r.Eligible {
		for i := range warm.Flight.Windows {
			warm.Flight.Windows[i].Signature = "unknown"
		}
	}
	r.Gaps = classifyMFGuestGaps(warm, r.Eligible)
	return r
}

func overlapMF(a, b, c, d int64) bool { return max(a, c) < min(b, d) }

func classifyMFGuestGaps(warm mfstall.PhaseReport, eligible bool) []guestGap {
	out := []guestGap{}
	for _, e := range warm.Events {
		if e.PreviousCompletionNS == 0 || e.EndNS-e.PreviousCompletionNS < int64(100*time.Millisecond) {
			continue
		}
		if e.Stage != "native-view" && e.Stage != "overlay-scene" && (e.Stage != "dxgi-present" || e.Result != 0) {
			continue
		}
		result := guestGap{Channel: e.Stage, FromNS: e.PreviousCompletionNS, ToNS: e.EndNS,
			Signature: "unknown", AppClock: "unknown", Buffer: "none-observed", Danmaku: e.Danmaku}
		hasPresent := false
		for _, other := range warm.Events {
			if other.PreviousCompletionNS == 0 || !overlapMF(result.FromNS, result.ToNS, other.PreviousCompletionNS, other.EndNS) {
				continue
			}
			switch other.Stage {
			case "native-view":
				result.ViewGap = true
			case "overlay-scene":
				result.OverlayGap = true
			case "dxgi-present":
				hasPresent = hasPresent || other.Result == 0
			}
		}
		if e.Stage != "dxgi-present" && hasPresent {
			continue // the renderer gap already records this observed effect
		}
		clockMatches := 0
		for _, clock := range warm.ClockIntervals {
			if overlapMF(result.FromNS, result.ToNS, clock.Before.AtNS, clock.After.AtNS) {
				clockMatches++
				switch {
				case clock.After.PositionMS > clock.Before.PositionMS:
					result.AppClock = "advanced"
				case clock.After.PositionMS == clock.Before.PositionMS:
					result.AppClock = "repeated"
				}
			}
		}
		if clockMatches != 1 {
			result.AppClock = "unknown"
		}
		if warm.Buffer.Omitted != 0 || warm.Buffer.ClockViews == 0 {
			result.Buffer = "unknown"
		} else {
			for _, interval := range warm.Buffer.Intervals {
				if interval.FirstSeenNS >= result.FromNS && interval.FirstSeenNS <= result.ToNS ||
					overlapMF(result.FromNS, result.ToNS, interval.FirstSeenNS, interval.LastSeenNS) {
					result.Buffer = "observed"
					break
				}
				if overlapMF(result.FromNS, result.ToNS, interval.PossibleFromNS, interval.ToNS) {
					result.Buffer = "possible"
				}
			}
		}
		if eligible && e.Stage == "dxgi-present" && result.Buffer == "none-observed" {
			if warm.Flight == nil {
				result.Signature = mfGuestSignature(result, warm)
			} else {
				for _, window := range warm.Flight.Windows {
					if window.Complete && window.GapFromNS == result.FromNS && window.GapToNS == result.ToNS {
						result.Signature = window.Signature
						break
					}
				}
			}
		}
		out = append(out, result)
	}
	return out
}

func mfGuestSignature(g guestGap, warm mfstall.PhaseReport) string {
	var candidate string
	matches := 0
	count := func(stage string, start, end int64) {
		if start >= g.FromNS && end <= g.ToNS && end-start >= int64(100*time.Millisecond) {
			candidate = stage
			matches++
		}
	}
	for _, w := range warm.Writers {
		if !w.Paired || w.TransferHR != 0 || w.Injected || !g.ViewGap {
			continue
		}
		before := w.StartNS
		for i, name := range [...]string{"writer-acquire", "writer-pre-transfer", "mf-transfer-call", "writer-post-transfer", "writer-release"} {
			count(name, before, w.AtNS[i])
			before = w.AtNS[i]
		}
	}
	for _, e := range warm.Events {
		switch e.Stage {
		case "mf-tick", "danmaku-work", "comment-install":
			if g.ViewGap {
				count(e.Stage, e.StartNS, e.EndNS)
			}
		case "renderer-read-key":
			if e.Result == 0 {
				count(e.Stage, e.StartNS, e.EndNS)
			}
		case "dxgi-present":
			if e.Result == 0 {
				count("dxgi-present-call", e.StartNS, e.EndNS)
			}
		}
	}
	if matches == 1 {
		return candidate
	}
	return "unknown"
}
