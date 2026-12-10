//go:build linux || (windows && (amd64 || arm64))

package video

import (
	"fmt"
	"sync/atomic"

	"github.com/egoist/mygo/internal/scene"
)

// AVI rawvideo does not preserve color metadata. Use the source's declared
// matrix/range; for the synthetic untagged 8-bit fixture match swscale's 601
// limited default. Unsupported matrices are explicit in this experiment.
func ffmpegNV12Matrix(space, rng string) (scene.YUVMatrix, error) {
	var m scene.YUVMatrix
	switch space {
	case "", "unknown", "bt470bg", "smpte170m":
		m = scene.BT601
	case "bt709":
		m = scene.BT709
	case "bt2020nc":
		m = scene.BT2020
	default:
		return 0, fmt.Errorf("FFmpeg NV12: unsupported source matrix %q", space)
	}
	switch rng {
	case "", "unknown", "tv":
		return m, nil
	case "pc":
		return m + scene.FullRange, nil
	default:
		return 0, fmt.Errorf("FFmpeg NV12: unsupported source range %q", rng)
	}
}

type FFmpegFixtureCounters struct {
	frames, bytes                      atomic.Int64
	converts, convertNS, rgbaCopyBytes atomic.Int64
	late, replaced                     atomic.Int64
	interleaveSkipped                  atomic.Int64
	buffering, underruns               atomic.Int64
	pcmRead, pcmSubmitted, peakPCM     atomic.Int64
}

// AudioSubmittedFrames counts sample frames accepted by the fixture's sink.
func (s *FFmpegFixtureCounters) AudioSubmittedFrames() int64 {
	return s.pcmSubmitted.Load()
}

func (s *FFmpegFixtureCounters) Summary() string {
	return fmt.Sprintf("pipe_frames=%d pipe_video_bytes=%d cpu_pixel_passes=%d cpu_pixel_ms=%.3f app_rgba_copy_bytes=%d due_frames_skipped=%d unseen_frames_replaced=%d interleave_video_discarded=%d buffering_starts=%d audio_underruns=%d pipe_pcm_frames=%d audio_submitted_frames=%d peak_pcm_queue_bytes=%d",
		s.frames.Load(), s.bytes.Load(), s.converts.Load(), float64(s.convertNS.Load())/1e6, s.rgbaCopyBytes.Load(),
		s.late.Load(), s.replaced.Load(), s.interleaveSkipped.Load(), s.buffering.Load(), s.underruns.Load(),
		s.pcmRead.Load(), s.AudioSubmittedFrames(), s.peakPCM.Load())
}
