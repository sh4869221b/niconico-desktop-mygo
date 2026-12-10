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
)

type ffmpegPlayback struct {
	openAudio func() (ffmpegAudio, error)
	output    <-chan ffmpegPacket
	audio     ffmpegAudio
	stats     *FFmpegFixtureCounters

	interval, pos, videoEnd time.Duration
	frames                  [ffmpegFrameQueue]*ffmpegFrame
	frameCount              int
	first                   bool
	pcm                     []byte

	hasAudio, audioStarted bool
	audioBase              time.Duration
	submitted              int64
	anchor                 time.Time
	anchorPos              time.Duration
}

func (s *ffmpegPlayback) input() <-chan ffmpegPacket {
	if s.frameCount == len(s.frames) || len(s.pcm) >= ffmpegPCMQueue {
		return nil
	}
	return s.output
}

func (s *ffmpegPlayback) enqueue(packet ffmpegPacket) {
	if packet.frame != nil {
		s.frames[s.frameCount] = packet.frame
		s.frameCount++
		s.videoEnd = packet.frame.at + s.interval
	} else {
		s.pcm = append(s.pcm, packet.pcm...)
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
			s.hasAudio = s.output != nil
			return nil
		}
		audio, err := s.openAudio()
		if err != nil {
			return err
		}
		s.audio = audio
	}

	space, pending, played, err := s.audio.status()
	if err != nil {
		return err
	}
	s.updateAudioPosition(played)
	if pending == 0 && played >= ffmpegPCMTime(s.submitted) {
		if s.output == nil && len(s.pcm) == 0 {
			s.closeAudio()
			s.hasAudio = false
			return nil
		}
		if s.submitted > 0 {
			if s.stats != nil {
				s.stats.underruns.Add(1)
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
		pending += frames
	}
	if !s.audioStarted && pending > 0 {
		if err := s.audio.start(); err != nil {
			return err
		}
		s.audioStarted = true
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
