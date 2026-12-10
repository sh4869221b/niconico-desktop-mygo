//go:build linux || (windows && (amd64 || arm64))

package video

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/egoist/mygo/internal/media"
)

func (t ffmpegTools) readPCM(ctx context.Context, input, origin string, at time.Duration, rate float64, out chan<- []byte) error {
	args := append([]string{"-v", "error", "-nostdin", "-nostats", "-xerror"}, ffmpegHTTP...)
	args = append(args, "-copyts", "-itsoffset", origin, "-i", input, "-map", "0:a:0", "-sn", "-dn", "-map_metadata", "-1")
	args = appendFFmpegAudio(args, at, rate)
	args = append(args, "-flush_packets", "1", "-f", "s16le", "pipe:1")
	// Each chunk carries 20 ms at most. The queue can backpressure this
	// decoder independently of the video pipe, without buffering a track.
	const chunkBytes = ffmpegSampleRate * ffmpegBlockAlign / 50
	return t.runReader(ctx, "split-pcm", args, nil, func(stdout io.Reader) error {
		first := true
		for {
			buf := make([]byte, chunkBytes)
			n, err := io.ReadFull(stdout, buf)
			if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) {
				return err
			}
			if n%ffmpegBlockAlign != 0 {
				return errors.New("FFmpeg PCM pipe ended within a stereo sample")
			}
			if first {
				first = false
				t.startup.mark("split-first-pcm", "bytes=%d", n)
			}
			if t.stats != nil {
				t.stats.pcmRead.Add(int64(n / ffmpegBlockAlign))
			}
			select {
			case out <- buf[:n]:
			case <-ctx.Done():
				return ctx.Err()
			}
			if err != nil {
				return io.EOF
			}
		}
	})
}

func (e *ffmpegEngine) decodeSplit(ctx context.Context, run *ffmpegRun, at time.Duration, rate float64, info ffmpegMediaInfo) {
	videoOut, pcmOut := make(chan ffmpegPacket, 2), make(chan []byte, 2)
	format := make(chan ffmpegOutputFormat, 1)
	failures := make(chan error, 2)
	children, stop := context.WithCancel(ctx)
	var readers sync.WaitGroup
	defer func() {
		stop()
		readers.Wait()
		run.startup.mark("split-children-reaped", "")
	}()
	tools := e.tools
	tools.matrix, tools.startup = info.matrix, run.startup
	run.startup.mark("split-start", "origin_offset=%s", info.origin)
	start := func(part string, read func() error, closeOutput func()) {
		readers.Add(1)
		go func() {
			defer readers.Done()
			defer closeOutput()
			if err := read(); err != nil && children.Err() == nil {
				// Keep the failure observable even when the surviving reader
				// was blocked at a full queue or the window was paused.
				failures <- fmt.Errorf("FFmpeg split %s: %w", part, err)
				stop()
			}
		}()
	}
	start("video", func() error {
		return tools.readAVI(children, e.input, at, rate, info.fps, info.origin, videoOut, format)
	}, func() {
		close(format)
		close(videoOut)
	})
	start("audio", func() error {
		return tools.readPCM(children, e.input, info.origin, at, rate, pcmOut)
	}, func() { close(pcmOut) })

	session := ffmpegPlayback{openAudio: func() (ffmpegAudio, error) { return e.audio(children) },
		output: videoOut, pcmOutput: pcmOut, failure: failures, split: true, hasAudio: true,
		stats: e.tools.stats, startup: run.startup}
	defer session.closeAudio()
	select {
	case f, ok := <-format:
		if !ok {
			// A non-EOF video failure is published before format is closed.
			err := errors.New("FFmpeg split decoder produced no video stream")
			select {
			case err = <-failures:
			default:
			}
			e.publish(run, at, media.Failed, nil, err)
			return
		}
		if f.audio {
			e.publish(run, at, media.Failed, nil, errors.New("FFmpeg split video pipe unexpectedly contains audio"))
			return
		}
		session.interval = f.interval
	case err := <-failures:
		e.publish(run, at, media.Failed, nil, err)
		return
	case <-ctx.Done():
		return
	}
	e.playPackets(ctx, run, &session, at, rate, nil)
}
