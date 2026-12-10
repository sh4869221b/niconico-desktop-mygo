//go:build linux || (windows && (amd64 || arm64))

package video

import (
	"context"
	"errors"
	"time"
)

func (t ffmpegTools) readSplitVideo(ctx context.Context, original string, at time.Duration, rate float64, info ffmpegMediaInfo, packets chan<- ffmpegPacket, format chan<- ffmpegOutputFormat) error {
	if t.videoSeek != nil && at > 0 && rate == 1 {
		window := t.videoSeek(ctx, at, info.origin)
		if isFFmpegLoopback(window.Input) && window.Input != original && window.FirstPTS > 0 && window.Context != nil {
			candidate := t
			candidate.seekFirstPTS = window.FirstPTS
			committed, err := candidate.trySplitVideo(window.Context, window.Input, at, rate, info, packets, format)
			if window.Close != nil {
				window.Close()
			}
			if committed || ctx.Err() != nil {
				return err
			}
			t.startup.mark("video-seek-input", "mode=full-prefix reason=window-before-first-frame")
		} else {
			if window.Close != nil {
				window.Close()
			}
			t.startup.mark("video-seek-input", "mode=full-prefix reason=uncertified-window")
		}
	}
	return t.readAVI(ctx, original, at, rate, info.fps, info.origin, packets, format)
}

// The candidate can fall back only before it publishes its first picture.
// Audio continues on the original URL during the attempt. The candidate
// process is reaped before another process can render into this generation.
func (t ffmpegTools) trySplitVideo(ctx context.Context, candidate string, at time.Duration, rate float64, info ffmpegMediaInfo, out chan<- ffmpegPacket, format chan<- ffmpegOutputFormat) (bool, error) {
	ctx, cancel := context.WithCancel(ctx)
	packets := make(chan ffmpegPacket, 2)
	inFormat := make(chan ffmpegOutputFormat, 1)
	result := make(chan error, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		result <- t.readAVI(ctx, candidate, at, rate, info.fps, info.origin, packets, inFormat)
		close(packets)
	}()
	defer func() { cancel(); <-done }()

	var first ffmpegPacket
	select {
	case <-ctx.Done():
		return false, ctx.Err()
	case packet, ok := <-packets:
		if !ok {
			return false, <-result
		}
		first = packet
	}
	f := <-inFormat // readOutput sends this before any packet
	if f.audio || first.frame == nil {
		return false, errors.New("invalid split video window")
	}
	// A playlist can skip a failed fragment and still emit frames. Give
	// an input failure priority until this generation starts publishing.
	if err := ctx.Err(); err != nil {
		return false, err
	}
	select {
	case <-ctx.Done():
		return false, ctx.Err()
	case format <- f:
	}
	t.startup.mark("video-seek-input", "mode=certified-window first_output_at=%v", first.frame.at)
	for {
		select {
		case <-ctx.Done():
			return true, ctx.Err()
		case out <- first:
		}
		select {
		case <-ctx.Done():
			return true, ctx.Err()
		case packet, ok := <-packets:
			if !ok {
				return true, <-result
			}
			first = packet
		}
	}
}
