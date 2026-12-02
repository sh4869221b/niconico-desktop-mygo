//go:build mygo_ffmpeg

package video

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

type ffmpegOutputFormat struct {
	interval time.Duration
	audio    bool
}

type ffmpegTools struct {
	decoder, probe string
}

func isFFmpegLoopback(input string) bool {
	u, err := url.Parse(input)
	return err == nil && u.Scheme == "http" && u.Hostname() == "127.0.0.1" && u.Port() != "" &&
		u.User == nil && u.Opaque == "" && u.Fragment == ""
}

var setFFmpegProcessOptions = func(*exec.Cmd) {}

func ffmpegCommand(ctx context.Context, program string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, program, args...)
	// The app has already authenticated and rewritten the HLS URLs. Keep
	// local HTTP off inherited proxies and discard diagnostics containing URLs.
	for _, pair := range os.Environ() {
		name, _, _ := strings.Cut(pair, "=")
		switch strings.ToLower(name) {
		case "http_proxy", "https_proxy", "all_proxy":
			continue
		}
		cmd.Env = append(cmd.Env, pair)
	}
	cmd.Stderr = io.Discard
	setFFmpegProcessOptions(cmd)
	return cmd
}

var ffmpegHTTP = []string{"-protocol_whitelist", "http,tcp,crypto", "-rw_timeout", "10000000"}

type ffmpegMediaInfo struct {
	duration time.Duration
	fps      string
}

func (t ffmpegTools) mediaInfo(ctx context.Context, input string) ffmpegMediaInfo {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	info := ffmpegMediaInfo{fps: "30"}
	args := append([]string{"-v", "error"}, ffmpegHTTP...)
	args = append(args, "-select_streams", "v:0", "-show_entries", "format=duration:stream=r_frame_rate", "-of", "json", input)
	out, err := ffmpegCommand(ctx, t.probe, args...).Output()
	var data struct {
		Format  struct{ Duration string }
		Streams []struct {
			FPS string `json:"r_frame_rate"`
		}
	}
	if err != nil || json.Unmarshal(out, &data) != nil {
		return info
	}
	if seconds, err := strconv.ParseFloat(data.Format.Duration, 64); err == nil && seconds > 0 && seconds <= 365*24*60*60 {
		info.duration = time.Duration(seconds * float64(time.Second))
	}
	if len(data.Streams) > 0 {
		numerator, denominator, _ := strings.Cut(data.Streams[0].FPS, "/")
		n, nErr := strconv.ParseUint(numerator, 10, 31)
		d, dErr := strconv.ParseUint(denominator, 10, 31)
		if nErr == nil && dErr == nil && n > 0 && d > 0 && n <= 240*d {
			info.fps = fmt.Sprintf("%d/%d", n, d)
		}
	}
	return info
}

func (t ffmpegTools) read(ctx context.Context, input string, at time.Duration, rate float64, fps string, packets chan<- ffmpegPacket, format chan<- ffmpegOutputFormat) error {
	args := append([]string{"-v", "error", "-nostdin", "-xerror"}, ffmpegHTTP...)
	videoFilter := "fps=" + fps + ":start_time=0,format=bgra"
	audioFilter := "aresample=async=1000:first_pts=0"
	if at > 0 {
		// The HLS demuxer in FFmpeg 7.1 can skip a segment's initial
		// picture or produce no frames after an input seek on fMP4.
		// Trim decoded input on the original common timestamp instead.
		sec := strconv.FormatFloat(at.Seconds(), 'f', 6, 64)
		videoFilter = fmt.Sprintf("trim=start=%s,setpts=(PTS-%s/TB)/%.8f,%s", sec, sec, rate, videoFilter)
		audioFilter = fmt.Sprintf("atrim=start=%s,asetpts=PTS-%s/TB,%s", sec, sec, audioFilter)
	} else if rate != 1 {
		videoFilter = fmt.Sprintf("setpts=PTS/%.8f,%s", rate, videoFilter)
	}
	if rate != 1 {
		// atempo's range preserving every sample is 0.5..2 per stage.
		for rate < 0.5 {
			audioFilter += ",atempo=0.5"
			rate *= 2
		}
		for rate > 2 {
			audioFilter += ",atempo=2"
			rate /= 2
		}
		audioFilter += fmt.Sprintf(",atempo=%.8f", rate)
	}
	// The bounded reader needs audio and video in timestamp order. Leave
	// the muxer waiting for both streams instead of flushing one ahead.
	args = append(args, "-i", input, "-map", "0:v:0", "-map", "0:a:0?", "-sn", "-dn", "-map_metadata", "-1",
		"-vf", videoFilter, "-af", audioFilter, "-c:v", "rawvideo", "-threads:v", "1", "-c:a", "pcm_s16le",
		"-ac", "2", "-ar", "48000", "-max_interleave_delta", "0", "-flush_packets", "1", "-f", "avi", "pipe:1")
	processCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := ffmpegCommand(processCtx, t.decoder, args...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return errors.New("FFmpeg could not create the decoder pipe")
	}
	if err := cmd.Start(); err != nil {
		return errors.New("FFmpeg could not start the decoder")
	}
	parseErr := readFFmpegOutput(ctx, stdout, packets, format)
	if !errors.Is(parseErr, io.EOF) {
		cancel()
	}
	if waitErr := cmd.Wait(); waitErr != nil && (errors.Is(parseErr, io.EOF) || errors.Is(parseErr, io.ErrUnexpectedEOF)) {
		return fmt.Errorf("FFmpeg decoder failed (%w)", waitErr)
	}
	if errors.Is(parseErr, io.EOF) {
		return nil
	}
	return parseErr
}

func readFFmpegOutput(ctx context.Context, stdout io.Reader, packets chan<- ffmpegPacket, format chan<- ffmpegOutputFormat) error {
	a, err := openFFmpegAVI(stdout)
	if err != nil {
		return err
	}
	// Only the fields describing the format cross to the consumer. The
	// buffered reader and packet index remain owned by this goroutine.
	format <- ffmpegOutputFormat{interval: a.interval(), audio: a.audio}
	for {
		packet, err := a.packet()
		if err != nil {
			return err
		}
		select {
		case packets <- packet:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}
