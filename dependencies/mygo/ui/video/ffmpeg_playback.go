//go:build linux || (windows && (amd64 || arm64))

package video

import (
	"errors"
	"time"

	"github.com/egoist/mygo/internal/media"
)

const (
	ffmpegFrameQueue = 4
	ffmpegPCMQueue   = ffmpegSampleRate * ffmpegBlockAlign / 4
	// An ordinary enqueue could already reach this size if a maximum-sized
	// AVI PCM chunk arrived when the queue was one sample short of full.
	ffmpegPCMMaxQueued = ffmpegPCMQueue + ffmpegPCMMaxPacket - ffmpegBlockAlign
)

var errFFmpegInterleave = errors.New("FFmpeg AVI audio/video interleave exceeded the playback queue limits")

type ffmpegPlayback struct {
	openAudio func() (ffmpegAudio, error)
	output    <-chan ffmpegPacket
	pcmOutput <-chan []byte
	failure   <-chan error
	split     bool
	audio     ffmpegAudio
	stats     *FFmpegFixtureCounters
	startup   *ffmpegStartup

	interval, pos, videoEnd time.Duration
	frames                  [ffmpegFrameQueue]*ffmpegFrame
	frameCount              int
	first                   bool
	pcm                     []byte
	tracedIntake            int

	hasAudio, audioStarted bool
	loggedAudioStart       bool
	audioPoll, underrunAt  time.Time // fixture only
	tracedUnderruns        int
	audioBase              time.Duration
	submitted              int64
	anchor                 time.Time
	anchorPos              time.Duration
}

func (s *ffmpegPlayback) queueFull() bool {
	return s.frameCount == len(s.frames) || len(s.pcm) >= ffmpegPCMQueue
}

func (s *ffmpegPlayback) input(playing bool) <-chan ffmpegPacket {
	if s.split {
		if s.frameCount < len(s.frames) {
			return s.output
		}
		return nil
	}
	if !s.queueFull() || !s.first || (playing && s.hasAudio && !s.audioStarted && len(s.pcm) == 0) {
		return s.output
	}
	return nil
}

func (s *ffmpegPlayback) pcmInput() <-chan []byte {
	if len(s.pcm) < ffmpegPCMQueue {
		return s.pcmOutput
	}
	return nil
}

func (s *ffmpegPlayback) pcmEOF() bool {
	if s.split {
		return s.pcmOutput == nil
	}
	return s.output == nil
}

func (s *ffmpegPlayback) accept(packet ffmpegPacket) error {
	if s.startup != nil && s.queueFull() && s.tracedIntake < 16 {
		s.tracedIntake++
		kind := "pcm"
		if packet.frame != nil {
			kind = "video"
		}
		s.startup.mark("queue-recovery-packet", "head=%s pos=%v next_video_in=%v video_frames=%d pcm_bytes=%d",
			kind, s.pos, s.nextVideoIn(), s.frameCount, len(s.pcm))
	}
	if packet.frame != nil && s.frameCount == len(s.frames) {
		// The audio clock cannot release these earlier pictures. Keep the
		// earliest due pictures and the newest tail in the same four slots.
		// This can also reach AVI EOF when the audio ends before the video.
		s.frames[len(s.frames)-1] = packet.frame
		s.videoEnd = packet.frame.at + s.interval
		if s.stats != nil {
			s.stats.interleaveSkipped.Add(1)
		}
		return nil
	}
	if packet.frame == nil && len(s.pcm)+len(packet.pcm) > ffmpegPCMMaxQueued {
		return errFFmpegInterleave
	}
	s.enqueue(packet)
	return nil
}

func (s *ffmpegPlayback) nextVideoIn() time.Duration {
	if s.frameCount == 0 {
		return 0
	}
	return s.frames[0].at - s.pos
}

func (s *ffmpegPlayback) enqueue(packet ffmpegPacket) {
	if packet.frame != nil {
		s.frames[s.frameCount] = packet.frame
		s.frameCount++
		s.videoEnd = packet.frame.at + s.interval
	} else {
		s.pcm = append(s.pcm, packet.pcm...)
		if stats := s.stats; stats != nil {
			n := int64(len(s.pcm))
			for old := stats.peakPCM.Load(); n > old && !stats.peakPCM.CompareAndSwap(old, n); old = stats.peakPCM.Load() {
			}
		}
	}
}

func (s *ffmpegPlayback) advance(now time.Time, playing bool, gain float64) (*ffmpegFrame, media.State, error) {
	if !s.first {
		if s.frameCount == 0 {
			if s.output == nil {
				return nil, media.Failed, errors.New("FFmpeg produced no picture at the requested position")
			}
			return nil, media.Loading, nil
		}
		s.first = true
		// Show the new generation's first picture while sound is still held.
		return s.popFrame(), media.Ready, nil
	}
	if s.hasAudio {
		if err := s.advanceAudio(playing, gain); err != nil {
			return nil, media.Failed, err
		}
	}
	if !s.hasAudio {
		s.advanceVideoClock(now, playing)
	}

	var frame *ffmpegFrame
	if playing {
		for s.frameCount > 0 && s.frames[0].at <= s.pos {
			if s.stats != nil && frame != nil {
				s.stats.late.Add(1)
			}
			frame = s.popFrame()
		}
	}
	switch {
	case s.output == nil && !s.hasAudio && s.frameCount == 0 && s.pos >= s.videoEnd:
		return frame, media.Ended, nil
	case playing && !s.audioStarted && s.anchor.IsZero():
		return frame, media.Buffering, nil
	default:
		return frame, media.Ready, nil
	}
}

func (s *ffmpegPlayback) popFrame() *ffmpegFrame {
	frame := s.frames[0]
	copy(s.frames[:], s.frames[1:s.frameCount])
	s.frameCount--
	s.frames[s.frameCount] = nil
	return frame
}

func (s *ffmpegPlayback) advanceVideoClock(now time.Time, playing bool) {
	if !playing || s.pos >= s.videoEnd {
		s.anchor = time.Time{}
		return
	}
	if s.anchor.IsZero() {
		s.anchor, s.anchorPos = now, s.pos
	}
	s.pos = min(s.anchorPos+now.Sub(s.anchor), s.videoEnd)
	if s.pos >= s.videoEnd {
		s.anchor = time.Time{}
	}
}

func (s *ffmpegPlayback) advanceAudio(playing bool, gain float64) error {
	if !playing {
		if s.audioStarted {
			if err := s.audio.stop(); err != nil {
				return err
			}
			s.audioStarted = false
		}
		if s.audio != nil {
			_, _, played, err := s.audio.status()
			s.updateAudioPosition(played)
			return err
		}
		return nil
	}
	if s.audio == nil {
		if len(s.pcm) == 0 {
			s.hasAudio = !s.pcmEOF()
			return nil
		}
		s.startup.mark("audio-open", "pcm_bytes=%d", len(s.pcm))
		audio, err := s.openAudio()
		if err != nil {
			return err
		}
		s.audio = audio
		s.startup.mark("audio-opened", "")
	}

	var pollStarted time.Time
	if s.startup != nil {
		pollStarted = time.Now()
	}
	space, pending, played, err := s.audio.status()
	if err != nil {
		return err
	}
	var pollGap, statusTime time.Duration
	if s.startup != nil {
		now := time.Now()
		statusTime = now.Sub(pollStarted)
		if !s.audioPoll.IsZero() {
			pollGap = now.Sub(s.audioPoll)
		}
		s.audioPoll = now
	}
	s.updateAudioPosition(played)
	if pending == 0 && played >= ffmpegPCMTime(s.submitted) {
		if s.pcmEOF() && len(s.pcm) == 0 {
			s.closeAudio()
			s.hasAudio = false
			return nil
		}
		if s.submitted > 0 {
			if s.stats != nil {
				s.stats.underruns.Add(1)
			}
			if s.startup != nil && s.tracedUnderruns < 16 {
				s.tracedUnderruns++
				s.underrunAt = s.audioPoll
				s.startup.mark("audio-underrun", "event=%d pos=%v sink_played=%v submitted=%d sink_pending=%d sink_space=%d poll_gap=%v status_time=%v pcm_bytes=%d video_frames=%d next_video_in=%v pipe_pending=%d %s",
					s.tracedUnderruns, s.pos, played, s.submitted, pending, space, pollGap, statusTime, len(s.pcm), s.frameCount, s.nextVideoIn(), len(s.output), s.startup.pipeSummary())
			}
			// WASAPI's clock still runs through silence. Rebase it before
			// sending the next real sample after an underrun.
			if s.audioStarted {
				if err := s.audio.stop(); err != nil {
					return err
				}
				s.audioStarted = false
			}
			if err := s.audio.reset(); err != nil {
				return err
			}
			s.audioBase, s.submitted = s.pos, 0
		}
	}

	frames := min(space, len(s.pcm)/ffmpegBlockAlign)
	if frames > 0 {
		n := frames * ffmpegBlockAlign
		if err := s.audio.write(s.pcm[:n], gain); err != nil {
			return err
		}
		s.pcm = s.pcm[n:]
		s.submitted += int64(frames)
		if s.stats != nil {
			s.stats.pcmSubmitted.Add(int64(frames))
		}
		pending += frames
	}
	if !s.audioStarted && pending > 0 {
		if err := s.audio.start(); err != nil {
			return err
		}
		s.audioStarted = true
		if s.startup != nil && !s.loggedAudioStart {
			s.loggedAudioStart = true
			s.startup.mark("audio-clock-start", "pending_frames=%d written_frames=%d pcm_bytes_remaining=%d pos=%v", pending, frames, len(s.pcm), s.pos)
		}
		if !s.underrunAt.IsZero() {
			s.startup.mark("audio-refill", "event=%d pos=%v wait=%v written_frames=%d sink_pending=%d pcm_bytes_remaining=%d %s",
				s.tracedUnderruns, s.pos, time.Since(s.underrunAt).Round(time.Microsecond), frames, pending, len(s.pcm), s.startup.pipeSummary())
			s.underrunAt = time.Time{}
		}
	}
	return nil
}

func (s *ffmpegPlayback) updateAudioPosition(played time.Duration) {
	s.pos = max(s.pos, s.audioBase+min(played, ffmpegPCMTime(s.submitted)))
}

func ffmpegPCMTime(frames int64) time.Duration {
	return time.Duration(frames/ffmpegSampleRate)*time.Second + time.Duration(frames%ffmpegSampleRate)*time.Second/ffmpegSampleRate
}

func (s *ffmpegPlayback) closeAudio() {
	if s.audio != nil {
		s.audio.close()
		s.audio = nil
		s.audioStarted = false
	}
}
