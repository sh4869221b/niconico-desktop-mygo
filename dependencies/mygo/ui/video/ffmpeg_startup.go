//go:build linux || (windows && (amd64 || arm64))

package video

import (
	"fmt"
	"sync"
	"time"
)

// The synthetic fixture traces each generation separately. The ordinary
// player leaves this nil. The trace reports only stages and scalar state.
type ffmpegStartup struct {
	log        func(string)
	generation uint64
	start      time.Time
	pipeMu     sync.Mutex
	pipe       ffmpegPipeTiming
}

func (s *ffmpegStartup) mark(stage string, format string, args ...any) {
	if s != nil {
		s.log(fmt.Sprintf("stage=%s generation=%d elapsed=%v %s", stage, s.generation,
			time.Since(s.start).Round(time.Microsecond), fmt.Sprintf(format, args...)))
	}
}

// Times are monotonic and relative to this generation. The pipe reader owns
// updates. The playback worker takes snapshots at underruns and refills.
type ffmpegPipeTiming struct {
	phase                                         string
	phaseAt, lastVideo, lastPCM, maxRead, maxSend time.Duration
	video, pcm, pcmSamples, videoRun, maxVideoRun int64
}

func (s *ffmpegStartup) pipePhase(phase string) {
	if s == nil {
		return
	}
	s.pipeMu.Lock()
	now := time.Since(s.start)
	if s.pipe.phase == "deliver" {
		s.pipe.maxSend = max(s.pipe.maxSend, now-s.pipe.phaseAt)
	}
	s.pipe.phase, s.pipe.phaseAt = phase, now
	s.pipeMu.Unlock()
}

func (s *ffmpegStartup) pipePacket(packet ffmpegPacket) {
	if s == nil {
		return
	}
	s.pipeMu.Lock()
	p, now := &s.pipe, time.Since(s.start)
	p.maxRead = max(p.maxRead, now-p.phaseAt)
	p.phase, p.phaseAt = "deliver", now
	kind, at := "video", time.Duration(0)
	if packet.frame != nil {
		at = packet.frame.at
		p.video++
		p.lastVideo = now
		p.videoRun++
		p.maxVideoRun = max(p.maxVideoRun, p.videoRun)
	} else {
		kind, at = "pcm", ffmpegPCMTime(p.pcmSamples)
		p.pcm++
		p.pcmSamples += int64(len(packet.pcm) / ffmpegBlockAlign)
		p.lastPCM = now
		p.videoRun = 0
	}
	seq := p.video + p.pcm
	s.pipeMu.Unlock()
	if seq <= 12 {
		s.mark("pipe-startup-packet", "packet=%d kind=%s media_at=%v pcm_bytes=%d", seq, kind, at, len(packet.pcm))
	}
}

func (s *ffmpegStartup) pipeSummary() string {
	s.pipeMu.Lock()
	p, now := s.pipe, time.Since(s.start)
	s.pipeMu.Unlock()
	return fmt.Sprintf("pipe_phase=%s pipe_phase_ms=%d video_packets=%d pcm_packets=%d pipe_pcm_end=%v last_video_ms=%d last_pcm_ms=%d consecutive_video=%d max_consecutive_video=%d max_read_ms=%d max_send_ms=%d",
		p.phase, (now - p.phaseAt).Milliseconds(), p.video, p.pcm, ffmpegPCMTime(p.pcmSamples),
		(now - p.lastVideo).Milliseconds(), (now - p.lastPCM).Milliseconds(), p.videoRun, p.maxVideoRun, p.maxRead.Milliseconds(), p.maxSend.Milliseconds())
}
