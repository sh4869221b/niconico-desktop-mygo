//go:build linux || (windows && (amd64 || arm64))

package video

import (
	"context"
	"errors"
	"math"
	"sync"
	"time"

	"github.com/egoist/mygo/internal/media"
)

type ffmpegAudio interface {
	start() error
	stop() error
	reset() error
	// status returns available buffer space, pending frames and playback time
	// since the stream opened or was last reset.
	status() (space, pending int, played time.Duration, err error)
	write(pcm []byte, gain float64) error
	close()
}

type ffmpegEngine struct {
	ctx     context.Context
	input   string
	tools   ffmpegTools
	audio   func(context.Context) (ffmpegAudio, error)
	workers *sync.WaitGroup
	startup func(string)

	mu                        sync.Mutex
	run                       *ffmpegRun
	wake                      func()
	state                     media.State
	err                       error
	frame, taken              *ffmpegFrame
	position                  time.Duration
	info                      ffmpegMediaInfo
	rate, volume              float64
	playing, muted, loop      bool
	preparing, probed, closed bool
	generation                uint64
}

type ffmpegRun struct {
	cancel  context.CancelFunc
	done    chan struct{}
	control chan struct{}
	startup *ffmpegStartup
}

var (
	_ media.Engine        = (*ffmpegEngine)(nil)
	_ media.StartPreparer = (*ffmpegEngine)(nil)
)

func newFFmpegEngine(ctx context.Context, input string, tools ffmpegTools, audio func(context.Context) (ffmpegAudio, error)) *ffmpegEngine {
	return &ffmpegEngine{ctx: ctx, input: input, tools: tools, audio: audio, rate: 1, volume: 1}
}

func (e *ffmpegEngine) SetWake(wake func()) {
	e.mu.Lock()
	e.wake = wake
	e.mu.Unlock()
}

func (e *ffmpegEngine) Frame(time.Time) (media.Picture, bool, bool) {
	e.mu.Lock()
	if e.run == nil && !e.closed {
		e.restartLocked(0)
	}
	if e.frame == nil {
		e.mu.Unlock()
		return media.Picture{}, false, false
	}
	changed := e.taken != e.frame
	first := e.taken == nil
	if first {
		e.signalLocked()
	}
	e.taken = e.frame
	picture, run := e.frame.picture, e.run
	e.mu.Unlock()
	if first {
		run.startup.mark("ui-first-picture", "")
	}
	return picture, changed, true
}

func (e *ffmpegEngine) Interval() time.Duration { return 0 }

// The UI clears its bitmap until this generation has a decoded picture.
func (e *ffmpegEngine) DiscardPictureOnSeek() bool { return true }

func (e *ffmpegEngine) State() (media.State, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.state, e.err
}

func (e *ffmpegEngine) Size() (int, int) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.frame == nil {
		return 0, 0
	}
	return e.frame.picture.W, e.frame.picture.H
}

func (e *ffmpegEngine) Duration() time.Duration {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.info.duration
}

func (e *ffmpegEngine) Position() time.Duration {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.position
}

func (e *ffmpegEngine) ConfirmedPosition() (time.Duration, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.position, e.taken != nil && !e.preparing && !e.closed && e.err == nil
}

func (e *ffmpegEngine) Play() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.playing = true
	e.signalLocked()
}

func (e *ffmpegEngine) Pause() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.playing = false
	e.signalLocked()
}

func (e *ffmpegEngine) Seek(at time.Duration) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.closed {
		e.restartLocked(at)
	}
}

func (e *ffmpegEngine) PrepareStart(at time.Duration) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.closed {
		e.preparing = true
		e.restartLocked(at)
	}
}

func (e *ffmpegEngine) PresentStart() {
	e.mu.Lock()
	run, wasPreparing := e.run, e.preparing
	e.preparing = false
	e.signalLocked()
	e.mu.Unlock()
	if run != nil && wasPreparing {
		run.startup.mark("presentation-handoff", "")
	}
}

func (e *ffmpegEngine) SetLoop(loop bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.loop = loop
}

func (e *ffmpegEngine) SetRate(rate float64) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if rate <= 0 || math.IsNaN(rate) {
		rate = 1
	}
	rate = min(max(rate, 0.0625), 16)
	if !e.closed && e.rate != rate {
		e.rate = rate
		if e.run != nil && e.state != media.Ended && e.state != media.Failed {
			e.restartLocked(e.position)
		}
	}
}

func (e *ffmpegEngine) SetVolume(volume float64) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if math.IsNaN(volume) {
		volume = 0
	}
	e.volume = min(max(volume, 0), 1)
	e.signalLocked()
}

func (e *ffmpegEngine) SetMuted(muted bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.muted = muted
	e.signalLocked()
}

func (e *ffmpegEngine) Close() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return nil
	}
	e.closed, e.wake, e.frame, e.taken, e.state = true, nil, nil, nil, media.Ended
	if e.run != nil {
		e.run.cancel()
	}
	return nil
}

func (e *ffmpegEngine) signalLocked() {
	if e.run != nil {
		select {
		case e.run.control <- struct{}{}:
		default:
		}
	}
}

func (e *ffmpegEngine) restartLocked(at time.Duration) {
	previous := e.run
	if previous != nil {
		previous.cancel()
	}
	ctx, cancel := context.WithCancel(e.ctx)
	run := &ffmpegRun{cancel: cancel, done: make(chan struct{}), control: make(chan struct{}, 1)}
	if e.startup != nil {
		e.generation++
		run.startup = &ffmpegStartup{log: e.startup, generation: e.generation, start: time.Now()}
	}
	e.run, e.frame, e.taken, e.err = run, nil, nil, nil
	e.position, e.state = max(at, 0), media.Buffering
	if e.preparing || previous == nil {
		e.state = media.Loading
	}
	if e.workers != nil {
		e.workers.Add(1)
	}
	go e.decode(ctx, run, previous, e.position, e.rate)
}

func (e *ffmpegEngine) decode(ctx context.Context, run, previous *ffmpegRun, at time.Duration, rate float64) {
	if e.workers != nil {
		defer e.workers.Done()
	}
	defer close(run.done)
	defer run.cancel()
	if previous != nil {
		// Keep the cleanup order even if this generation was superseded before
		// it started. The next generation may be waiting on us.
		<-previous.done
	}
	if ctx.Err() != nil {
		return
	}
	if gate := e.tools.splitGate; gate != nil {
		select {
		case gate <- struct{}{}:
			defer func() { <-gate }()
		case <-ctx.Done():
			return
		}
	}
	run.startup.mark("decode-start", "at=%v", at)
	e.mu.Lock()
	info, probed := e.info, e.probed
	e.mu.Unlock()
	if !probed {
		var err error
		info, err = e.tools.mediaInfo(ctx, e.input)
		if err != nil {
			if ctx.Err() == nil {
				e.publish(run, at, media.Failed, nil, err)
			}
			return
		}
		e.mu.Lock()
		if e.run == run && !e.closed {
			e.info, e.probed = info, true
		}
		e.mu.Unlock()
	}
	if ctx.Err() != nil {
		return
	}
	if duration := info.duration; duration > 0 && at >= duration {
		at = max(0, duration-100*time.Millisecond)
	}
	if e.tools.split {
		e.decodeSplit(ctx, run, at, rate, info)
		return
	}
	packets := make(chan ffmpegPacket, 2)
	format := make(chan ffmpegOutputFormat, 1)
	finished := make(chan struct{})
	var readErr error
	go func() {
		tools := e.tools
		tools.matrix = info.matrix
		tools.startup = run.startup
		readErr = tools.read(ctx, e.input, at, rate, info.fps, packets, format)
		close(finished)
		close(format)
		close(packets)
	}()
	defer func() {
		run.cancel()
		<-finished // the child has been reaped even after cancellation
	}()
	session := ffmpegPlayback{openAudio: func() (ffmpegAudio, error) { return e.audio(ctx) }, output: packets, stats: e.tools.stats, startup: run.startup}
	defer session.closeAudio()
	select {
	case f, ok := <-format:
		if !ok {
			err := readErr
			if err == nil {
				err = errors.New("FFmpeg produced no video stream")
			}
			e.publish(run, at, media.Failed, nil, err)
			return
		}
		session.interval, session.hasAudio = f.interval, f.audio
		run.startup.mark("playback-format", "interval=%v audio=%t", f.interval, f.audio)
	case <-ctx.Done():
		return
	}
	e.playPackets(ctx, run, &session, at, rate, func() error { return readErr })
}

func (e *ffmpegEngine) playPackets(ctx context.Context, run *ffmpegRun, session *ffmpegPlayback, at time.Duration, rate float64, readError func() error) {
	timer := time.NewTimer(time.Hour)
	defer timer.Stop()
	timer.Stop()
	fail := func(err error) { e.publish(run, at+scaleFFmpegTime(session.pos, rate), media.Failed, nil, err) }
	var loggedGate, loggedWaitingPicture, loggedWaitingAudio bool
	for ctx.Err() == nil {
		select {
		case err := <-session.failure:
			fail(err)
			return
		default:
		}
		playing, gain := e.controls(run)
		now := time.Now()
		hadFirst := session.first
		frame, state, err := session.advance(now, playing, gain)
		if err != nil {
			select {
			case err = <-session.failure:
			default:
			}
			fail(err)
			return
		}
		if session.first {
			if !hadFirst {
				run.startup.mark("engine-first-picture", "frames=%d pcm_bytes=%d", session.frameCount, len(session.pcm))
			}
			e.publish(run, at+scaleFFmpegTime(session.pos, rate), state, frame, nil)
		}
		if state == media.Ended {
			select {
			case err := <-session.failure:
				fail(err)
				return
			default:
			}
			e.mu.Lock()
			if e.run == run && !e.closed && e.loop && e.playing {
				e.restartLocked(0)
			}
			e.mu.Unlock()
			return
		}

		var clock <-chan time.Time
		if playing && (session.audioStarted || !session.anchor.IsZero()) {
			timer.Reset(5 * time.Millisecond)
			clock = timer.C
		}
		input := session.input(playing)
		if run.startup != nil && session.queueFull() && session.output != nil && clock == nil {
			switch {
			case !session.first && !loggedWaitingPicture:
				loggedWaitingPicture = true
				run.startup.mark("queue-wait-picture", "frames=%d pcm_bytes=%d pipe_pending=%d", session.frameCount, len(session.pcm), len(session.output))
			case playing && !loggedWaitingAudio:
				loggedWaitingAudio = true
				run.startup.mark("queue-wait-audio", "frames=%d pcm_bytes=%d pipe_pending=%d pos=%v next_video_in=%v", session.frameCount, len(session.pcm), len(session.output), session.pos, session.nextVideoIn())
			case session.first && !playing && !loggedGate:
				loggedGate = true
				run.startup.mark("queue-wait-controls", "frames=%d pcm_bytes=%d pipe_pending=%d", session.frameCount, len(session.pcm), len(session.output))
			}
		}
		select {
		case <-ctx.Done():
			return
		case err := <-session.failure:
			fail(err)
			return
		case <-run.control:
		case <-clock:
		case pcm, ok := <-session.pcmInput():
			if ok {
				session.enqueue(ffmpegPacket{pcm: pcm})
			} else {
				session.pcmOutput = nil
			}
		case packet, ok := <-input:
			if !ok {
				if readError != nil {
					if err := readError(); err != nil {
						fail(err)
						return
					}
				}
				session.output = nil
			} else if session.split {
				session.enqueue(packet)
			} else if err := session.accept(packet); err != nil {
				fail(err)
				return
			}
		}
		timer.Stop()
	}
}

func scaleFFmpegTime(elapsed time.Duration, rate float64) time.Duration {
	return time.Duration(float64(elapsed) * rate)
}

func (e *ffmpegEngine) controls(run *ffmpegRun) (bool, float64) {
	e.mu.Lock()
	defer e.mu.Unlock()
	gain := e.volume
	if e.muted {
		gain = 0
	}
	return e.run == run && !e.closed && e.playing && !e.preparing && e.taken != nil, gain
}

func (e *ffmpegEngine) publish(run *ffmpegRun, at time.Duration, state media.State, f *ffmpegFrame, err error) {
	e.mu.Lock()
	if e.closed || e.run != run {
		e.mu.Unlock()
		return
	}
	wake := e.wake
	changed := e.state != state || f != nil
	if stats := e.tools.stats; stats != nil && state == media.Buffering && e.state != media.Buffering && e.taken != nil && e.playing {
		stats.buffering.Add(1)
	}
	e.state, e.err, e.position = state, err, at
	if e.info.duration > 0 {
		e.position = min(e.position, e.info.duration)
	}
	if f != nil {
		if stats := e.tools.stats; stats != nil && e.frame != nil && e.taken != e.frame {
			stats.replaced.Add(1)
		}
		e.frame = f
	}
	e.mu.Unlock()
	if changed && wake != nil {
		wake()
	}
}
