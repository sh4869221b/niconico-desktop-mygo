//go:build mygo_measure58 && (amd64 || arm64)

package main

import (
	"errors"
	"os"
	"testing"
	"time"
)

type guestPlaybackFixture struct {
	videoID         string
	local           bool
	traffic         guestTraffic
	track           string
	opened          time.Time
	first, steady   bool
	measured        bool
	seekAt          time.Duration
	seekStarted     time.Time
	landed, resumed bool
	width, height   int
	priorTraffic    guestTotals
	before          map[uint32]string
	buffering       bool
	bufferingStarts int
	priorBuffering  int
}

func TestGuestBackendFixture(t *testing.T) {
	id := os.Getenv("MYGO_GUEST_VIDEO_ID")
	if id == "" {
		t.Skip("optional guest comparison")
	}
	if !watchSegment.MatchString(id) {
		t.Fatal("guest comparison requires a public video ID")
	}
	local := os.Getenv("MYGO_GUEST_LOCAL_CONTROL") == "1"
	if os.Getenv("MYGO_FFMPEG_FIXTURE_TRACE") != "" ||
		(!local && os.Getenv("MYGO_FFMPEG_FIXTURE_AUDIO_CLOCK") != "") {
		t.Fatal("guest comparison uses aggregate counters and the real audio endpoint")
	}
	g := &guestPlaybackFixture{videoID: id, local: local}
	testFFmpegPlaybackFixture(t, g)
}

// Playback milestones are sampled by the existing native fixture observer.
// MF's opaque engine does not expose its audio output queue.
func (g *guestPlaybackFixture) tick(t *testing.T, n *nativePlayer, gpu *gpuFixture, closeFixture func(error)) {
	s := n.stream
	at := s.Position()
	if !g.first {
		if _, confirmed := s.ConfirmedPosition(); !confirmed {
			return
		}
		duration := s.Duration()
		if duration <= 0 {
			return
		}
		// MF may report the final video timestamp instead of the
		// container duration. Allow the same small tolerance used
		// when matching the three reported durations.
		const durationTolerance = 150 * time.Millisecond
		if duration < 20*time.Second-durationTolerance || duration > 180*time.Second+durationTolerance {
			t.Logf("stage=guest-result outcome=duration-out-of-scope duration_ms=%d", duration.Milliseconds())
			closeFixture(errors.New("guest fixture needs a known duration from 20 to 180 seconds"))
			return
		}
		g.width, g.height = s.Size()
		g.first = true
		t.Logf("stage=guest-first-picture elapsed_ms=%d width=%d height=%d %s",
			time.Since(g.opened).Milliseconds(), g.width, g.height, g.traffic.totals())
		t.Logf("stage=guest-profile track=%s width=%d height=%d duration_ms=%d", g.track, g.width, g.height, s.Duration().Milliseconds())
	}
	w, h := s.Size()
	if w > 0 && h > 0 && (w != g.width || h != g.height) {
		t.Log("stage=guest-result outcome=dimensions-changed")
		closeFixture(errors.New("guest representation changed dimensions"))
		return
	}
	buffering := !s.Paused() && !s.Preparing() && s.Buffering()
	if buffering && !g.buffering {
		g.bufferingStarts++
	}
	g.buffering = buffering

	if !g.steady && at >= 5*time.Second {
		g.steady = true
		g.logPhase(t, "steady-start", at, gpu)
		g.priorTraffic, g.priorBuffering = g.traffic.totals(), g.bufferingStarts
	}
	if g.steady && !g.measured && at >= 15*time.Second {
		g.measured = true
		g.logPhase(t, "steady-end", at, gpu)
		t.Logf("stage=guest-steady-delta %s sampled_buffering_starts=%d", g.traffic.totals().since(g.priorTraffic),
			g.bufferingStarts-g.priorBuffering)
		s.Pause()
		if gpu != nil && gpu.transport != nil {
			var err error
			g.before, err = fixtureChildren()
			if err != nil {
				closeFixture(errors.New("guest child process snapshot unavailable"))
				return
			}
		}
		g.seekAt = s.Duration() - 3250*time.Millisecond
		g.seekStarted = time.Now()
		g.logPhase(t, "seek-start", at, gpu)
		n.seek(g.seekAt, "guest-fixture")
		return
	}
	if g.seekAt > 0 && !g.landed {
		if position, known := s.ConfirmedPosition(); known && s.Paused() &&
			position >= g.seekAt-150*time.Millisecond && position <= g.seekAt+150*time.Millisecond {
			if g.before != nil {
				wantChildren := 1
				if gpu.split {
					wantChildren = 2
				}
				if err := verifyFixtureReplacement(g.before, wantChildren); err != nil {
					closeFixture(err)
					return
				}
			}
			g.landed = true
			t.Logf("stage=guest-seek-landed target_ms=%d actual_ms=%d elapsed_ms=%d", g.seekAt.Milliseconds(),
				position.Milliseconds(), time.Since(g.seekStarted).Milliseconds())
			s.Play()
		}
	}
	if g.landed && !g.resumed && at >= g.seekAt+250*time.Millisecond {
		g.resumed = true
		g.logPhase(t, "seek-resumed", at, gpu)
	}
	if s.Ended() {
		if !g.measured || !g.resumed || at < s.Duration()-500*time.Millisecond {
			closeFixture(errors.New("guest fixture reached an unexpected playback end"))
			return
		}
		if gpu != nil && gpu.required && gpu.proven.Load() < 2 {
			closeFixture(errors.New("guest hardware proof missing in a playback generation"))
			return
		}
		g.logPhase(t, "end", at, gpu)
		closeFixture(nil)
	}
}

func (g *guestPlaybackFixture) logPhase(t *testing.T, phase string, at time.Duration, gpu *gpuFixture) {
	t.Logf("stage=guest-phase name=%s position_ms=%d %s sampled_buffering_starts=%d",
		phase, at.Milliseconds(), g.traffic.totals(), g.bufferingStarts)
	if gpu != nil && gpu.transport != nil {
		t.Logf("stage=guest-decoder-phase name=%s gpu_generations=%d %s", phase, gpu.proven.Load(), gpu.transport())
	}
}
