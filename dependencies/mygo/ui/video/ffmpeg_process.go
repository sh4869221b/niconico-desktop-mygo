//go:build linux || (windows && (amd64 || arm64))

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
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/internal/scene"
)

type ffmpegOutputFormat struct {
	interval time.Duration
	audio    bool
}

type ffmpegTools struct {
	decoder, probe string
	gpu            *ffmpegGPUDiagnostic
	nv12           bool
	matrix         scene.YUVMatrix
	stats          *FFmpegFixtureCounters
	startup        *ffmpegStartup
}

func isFFmpegLoopback(input string) bool {
	u, err := url.Parse(input)
	if err != nil || u.Scheme != "http" || u.Hostname() != "127.0.0.1" || u.User != nil ||
		u.Opaque != "" || u.Fragment != "" || u.RawQuery != "" || u.ForceQuery || u.RawPath != "" {
		return false
	}
	port, err := strconv.ParseUint(u.Port(), 10, 16)
	return err == nil && port != 0 && strings.HasSuffix(u.Path, ".m3u8")
}

var setFFmpegProcessOptions = func(*exec.Cmd) {}

func ffmpegCommand(ctx context.Context, program string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, program, args...)
	cmd.Dir = filepath.Dir(program)
	// Keep proxy configuration, report files and unrelated environment
	// variables out of the child. Windows may require the OS and temp paths.
	cmd.Env = []string{}
	for _, pair := range os.Environ() {
		name, _, _ := strings.Cut(pair, "=")
		switch strings.ToLower(name) {
		case "systemroot", "windir", "temp", "tmp", "tmpdir":
			cmd.Env = append(cmd.Env, pair)
		}
	}
	cmd.Stderr = io.Discard
	setFFmpegProcessOptions(cmd)
	return cmd
}

var ffmpegHTTP = []string{"-max_alloc", "100663296", "-protocol_whitelist", "http,tcp,crypto", "-format_whitelist", "hls,mov,mpegts,aac", "-rw_timeout", "10000000", "-f", "hls"}

type ffmpegMediaInfo struct {
	duration time.Duration
	fps      string
	matrix   scene.YUVMatrix
}

func (t ffmpegTools) mediaInfo(ctx context.Context, input string) (ffmpegMediaInfo, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	info := ffmpegMediaInfo{fps: "30"}
	args := append([]string{"-v", "error"}, ffmpegHTTP...)
	args = append(args, "-select_streams", "v:0", "-show_entries", "format=duration:stream=r_frame_rate,color_space,color_range", "-of", "json", input)
	cmd := ffmpegCommand(ctx, t.probe, args...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return info, errors.New("FFprobe の読み取りを開始できませんでした。")
	}
	if err := cmd.Start(); err != nil {
		return info, errors.New("ffprobe.exe を実行できませんでした。インストールを確認してください。")
	}
	const limit = 16 << 10
	out, readErr := io.ReadAll(io.LimitReader(stdout, limit+1))
	if readErr != nil || len(out) > limit {
		cancel()
	}
	waitErr := cmd.Wait()
	var data struct {
		Format  struct{ Duration string }
		Streams []struct {
			FPS   string `json:"r_frame_rate"`
			Space string `json:"color_space"`
			Range string `json:"color_range"`
		}
	}
	if readErr != nil || len(out) > limit || waitErr != nil || json.Unmarshal(out, &data) != nil || len(data.Streams) == 0 {
		return info, errors.New("FFprobe がローカル配信の映像情報を取得できませんでした。FFmpeg の構成または配信形式を確認してください。")
	}
	if seconds, err := strconv.ParseFloat(data.Format.Duration, 64); err == nil && seconds > 0 && seconds <= 365*24*60*60 {
		info.duration = time.Duration(seconds * float64(time.Second))
	}
	if len(data.Streams) > 0 {
		if t.nv12 {
			var err error
			info.matrix, err = ffmpegNV12Matrix(data.Streams[0].Space, data.Streams[0].Range)
			if err != nil {
				return info, err
			}
		}
		numerator, denominator, _ := strings.Cut(data.Streams[0].FPS, "/")
		n, nErr := strconv.ParseUint(numerator, 10, 31)
		d, dErr := strconv.ParseUint(denominator, 10, 31)
		if nErr == nil && dErr == nil && n > 0 && d > 0 && n <= 240*d {
			info.fps = fmt.Sprintf("%d/%d", n, d)
		}
	}
	return info, nil
}

func (t ffmpegTools) read(ctx context.Context, input string, at time.Duration, rate float64, fps string, packets chan<- ffmpegPacket, format chan<- ffmpegOutputFormat) error {
	level := "error"
	if t.gpu != nil {
		level = "info"
	}
	args := append([]string{"-v", level, "-nostdin", "-nostats", "-xerror"}, ffmpegHTTP...)
	pix := "bgra"
	if t.nv12 {
		pix = "nv12"
	}
	videoFilter := "fps=" + fps + ":start_time=0,format=" + pix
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
	var trace *ffmpegGPUTrace
	if t.gpu != nil {
		args, videoFilter = t.gpu.decoderArgs(args, videoFilter)
		trace = newFFmpegGPUTrace(t.gpu)
	}
	// The bounded reader needs audio and video in timestamp order. Leave
	// the muxer waiting for both streams instead of flushing one ahead.
	args = append(args, "-i", input, "-map", "0:v:0", "-map", "0:a:0?", "-sn", "-dn", "-map_metadata", "-1",
		"-vf", videoFilter, "-af", audioFilter, "-c:v", "rawvideo", "-threads:v", "1", "-c:a", "pcm_s16le",
		"-ac", "2", "-ar", "48000", "-max_interleave_delta", "0", "-flush_packets", "1")
	if t.nv12 {
		args = append(args, "-vtag", "NV12")
	}
	args = append(args, "-f", "avi", "pipe:1")
	processCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := ffmpegCommand(processCtx, t.decoder, args...)
	if trace != nil {
		cmd.Stderr = trace
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return errors.New("FFmpeg could not create the decoder pipe")
	}
	if err := cmd.Start(); err != nil {
		return errors.New("ffmpeg.exe を実行できませんでした。インストールを確認してください。")
	}
	var confirm func() error
	if trace != nil {
		confirm = func() error {
			if err := trace.confirm(ctx); err != nil {
				return err
			}
			if t.gpu.verified != nil {
				t.gpu.verified(at)
			}
			return nil
		}
	}
	parseErr := t.readOutput(ctx, stdout, packets, format, confirm)
	if !errors.Is(parseErr, io.EOF) {
		cancel()
	}
	waitErr := cmd.Wait()
	if trace != nil && ctx.Err() == nil {
		select {
		case <-trace.proven:
		default:
			return errFFmpegGPUNeeded
		}
	}
	if waitErr != nil && (errors.Is(parseErr, io.EOF) || errors.Is(parseErr, io.ErrUnexpectedEOF)) {
		return fmt.Errorf("FFmpeg decoder failed (%w)", waitErr)
	}
	if errors.Is(parseErr, io.EOF) {
		return nil
	}
	return parseErr
}

func (t ffmpegTools) readOutput(ctx context.Context, stdout io.Reader, packets chan<- ffmpegPacket, format chan<- ffmpegOutputFormat, confirm func() error) error {
	a, err := openFFmpegAVI(stdout)
	if err != nil {
		return err
	}
	if a.nv12 != t.nv12 {
		return errFFmpegAVI
	}
	a.matrix, a.stats = t.matrix, t.stats
	if confirm != nil {
		if err := confirm(); err != nil {
			return err
		}
	}
	// Only the fields describing the format cross to the consumer. The
	// buffered reader and packet index remain owned by this goroutine.
	t.startup.mark("avi-header", "size=%dx%d audio=%t nv12=%t", a.width, a.height, a.audio, a.nv12)
	format <- ffmpegOutputFormat{interval: a.interval(), audio: a.audio}
	defer t.startup.pipePhase("closed")
	var seenVideo, seenAudio bool
	for {
		t.startup.pipePhase("read")
		packet, err := a.packet()
		if err != nil {
			return err
		}
		if t.startup != nil {
			t.startup.pipePacket(packet)
			switch {
			case packet.frame != nil && !seenVideo:
				seenVideo = true
				t.startup.mark("pipe-first-video", "at=%v", packet.frame.at)
			case packet.frame == nil && !seenAudio:
				seenAudio = true
				t.startup.mark("pipe-first-audio", "bytes=%d after_video_frames=%d", len(packet.pcm), a.frame)
			}
		}
		select {
		case packets <- packet:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}
