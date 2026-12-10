//go:build linux || (windows && (amd64 || arm64))

package video

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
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
	split          bool
	splitGate      chan struct{} // shared by replacements in the Windows fixture
	matrix         scene.YUVMatrix
	stats          *FFmpegFixtureCounters
	startup        *ffmpegStartup
	observeFailure func(stage, categories string)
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
	origin   string // FFprobe's common start time, negated for -itsoffset
}

func (t ffmpegTools) mediaInfo(ctx context.Context, input string) (ffmpegMediaInfo, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	info := ffmpegMediaInfo{fps: "30"}
	args := append([]string{"-v", "error"}, ffmpegHTTP...)
	entries := "format=duration:stream=r_frame_rate,color_space,color_range"
	if t.split {
		entries = "format=duration,start_time:stream=codec_type,codec_name,r_frame_rate,color_space,color_range"
	} else {
		args = append(args, "-select_streams", "v:0")
	}
	args = append(args, "-show_entries", entries, "-of", "json", input)
	cmd := ffmpegCommand(ctx, t.probe, args...)
	var hints *FFmpegFailureHints
	if t.observeFailure != nil {
		hints = new(FFmpegFailureHints)
		cmd.Stderr = hints
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.reportFFmpegFailure("probe-start", "pipe-unavailable")
		return info, errors.New("FFprobe の読み取りを開始できませんでした。")
	}
	if err := cmd.Start(); err != nil {
		t.reportFFmpegFailure("probe-start", "process-unavailable")
		return info, errors.New("ffprobe.exe を実行できませんでした。インストールを確認してください。")
	}
	const limit = 16 << 10
	out, readErr := io.ReadAll(io.LimitReader(stdout, limit+1))
	if readErr != nil || len(out) > limit {
		cancel()
	}
	waitErr := cmd.Wait()
	var data struct {
		Format struct {
			Duration string
			Start    string `json:"start_time"`
		}
		Streams []struct {
			Kind  string `json:"codec_type"`
			Codec string `json:"codec_name"`
			FPS   string `json:"r_frame_rate"`
			Space string `json:"color_space"`
			Range string `json:"color_range"`
		}
	}
	if readErr != nil || len(out) > limit || waitErr != nil || json.Unmarshal(out, &data) != nil || len(data.Streams) == 0 {
		t.reportFFmpegFailure("probe-response", hints.Categories())
		return info, errors.New("FFprobe がローカル配信の映像情報を取得できませんでした。FFmpeg の構成または配信形式を確認してください。")
	}
	if seconds, err := strconv.ParseFloat(data.Format.Duration, 64); err == nil && seconds > 0 && seconds <= 365*24*60*60 {
		info.duration = time.Duration(seconds * float64(time.Second))
	}
	video := data.Streams[0]
	if t.split {
		var videos, audios int
		for _, stream := range data.Streams {
			switch {
			case stream.Kind == "video" && stream.Codec == "h264":
				videos++
				video = stream
			case stream.Kind == "audio" && stream.Codec == "aac":
				audios++
			}
		}
		start, err := strconv.ParseFloat(data.Format.Start, 64)
		if len(data.Streams) != 2 || videos != 1 || audios != 1 || err != nil || !(math.Abs(start) <= 365*24*60*60) {
			category := "stream-layout"
			if len(data.Streams) == 2 && videos == 1 && audios == 1 {
				category = "time-origin"
			}
			t.reportFFmpegFailure("probe-validation", category)
			return info, errors.New("FFmpeg split fixture requires one H.264 track, one AAC track, and a common input timestamp")
		}
		info.origin = strconv.FormatFloat(-start, 'f', 6, 64)
	}
	if t.nv12 {
		info.matrix, err = ffmpegNV12Matrix(video.Space, video.Range)
		if err != nil {
			t.reportFFmpegFailure("probe-validation", "pixel-color")
			return info, err
		}
	}
	numerator, denominator, _ := strings.Cut(video.FPS, "/")
	n, nErr := strconv.ParseUint(numerator, 10, 31)
	d, dErr := strconv.ParseUint(denominator, 10, 31)
	if nErr == nil && dErr == nil && n > 0 && d > 0 && n <= 240*d {
		info.fps = fmt.Sprintf("%d/%d", n, d)
	}
	return info, nil
}

func (t ffmpegTools) read(ctx context.Context, input string, at time.Duration, rate float64, fps string, packets chan<- ffmpegPacket, format chan<- ffmpegOutputFormat) error {
	return t.readAVI(ctx, input, at, rate, fps, "", packets, format)
}

func (t ffmpegTools) readAVI(ctx context.Context, input string, at time.Duration, rate float64, fps, origin string, packets chan<- ffmpegPacket, format chan<- ffmpegOutputFormat) error {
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
	if at > 0 {
		// The HLS demuxer in FFmpeg 7.1 can skip a segment's initial
		// picture or produce no frames after an input seek on fMP4.
		// Trim decoded input on the original common timestamp instead.
		sec := strconv.FormatFloat(at.Seconds(), 'f', 6, 64)
		videoFilter = fmt.Sprintf("trim=start=%s,setpts=(PTS-%s/TB)/%.8f,%s", sec, sec, rate, videoFilter)
	} else if rate != 1 {
		videoFilter = fmt.Sprintf("setpts=PTS/%.8f,%s", rate, videoFilter)
	}
	var trace *ffmpegGPUTrace
	if t.gpu != nil {
		args, videoFilter = t.gpu.decoderArgs(args, videoFilter)
		trace = newFFmpegGPUTrace(t.gpu)
	}
	if origin != "" {
		args = append(args, "-copyts", "-itsoffset", origin)
	}
	args = append(args, "-i", input, "-map", "0:v:0")
	if origin == "" {
		args = append(args, "-map", "0:a:0?")
	}
	args = append(args, "-sn", "-dn", "-map_metadata", "-1", "-vf", videoFilter, "-c:v", "rawvideo", "-threads:v", "1")
	if origin == "" {
		args = appendFFmpegAudio(args, at, rate)
	}
	// Keep DTS-ordered interleave for the combined transport.
	args = append(args, "-max_interleave_delta", "0", "-flush_packets", "1")
	if t.nv12 {
		args = append(args, "-vtag", "NV12")
	}
	args = append(args, "-f", "avi", "pipe:1")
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
	return t.runReader(ctx, "video-avi", args, trace, func(stdout io.Reader) error {
		return t.readOutput(ctx, stdout, packets, format, confirm)
	})
}

func appendFFmpegAudio(args []string, at time.Duration, rate float64) []string {
	filter := "aresample=async=1000:first_pts=0"
	if at > 0 {
		sec := strconv.FormatFloat(at.Seconds(), 'f', 6, 64)
		filter = fmt.Sprintf("atrim=start=%s,asetpts=PTS-%s/TB,%s", sec, sec, filter)
	}
	if rate != 1 {
		// atempo's range preserving every sample is 0.5..2 per stage.
		for rate < 0.5 {
			filter += ",atempo=0.5"
			rate *= 2
		}
		for rate > 2 {
			filter += ",atempo=2"
			rate /= 2
		}
		filter += fmt.Sprintf(",atempo=%.8f", rate)
	}
	return append(args, "-af", filter, "-c:a", "pcm_s16le", "-ac", "2", "-ar", "48000")
}

func (t ffmpegTools) reportFFmpegFailure(stage, categories string) {
	if t.observeFailure != nil {
		t.observeFailure(stage, categories)
	}
}

func (t ffmpegTools) runReader(ctx context.Context, stage string, args []string, trace *ffmpegGPUTrace, consume func(io.Reader) error) error {
	processCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := ffmpegCommand(processCtx, t.decoder, args...)
	if trace != nil {
		cmd.Stderr = trace
	}
	var hints *FFmpegFailureHints
	if t.observeFailure != nil {
		hints = new(FFmpegFailureHints)
		cmd.Stderr = io.MultiWriter(cmd.Stderr, hints)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.reportFFmpegFailure(stage, "pipe-unavailable")
		return errors.New("FFmpeg could not create the decoder pipe")
	}
	if err := cmd.Start(); err != nil {
		t.reportFFmpegFailure(stage, "process-unavailable")
		return errors.New("ffmpeg.exe を実行できませんでした。インストールを確認してください。")
	}
	parseErr := consume(stdout)
	if !errors.Is(parseErr, io.EOF) {
		cancel()
	}
	waitErr := cmd.Wait()
	if trace != nil && ctx.Err() == nil {
		select {
		case <-trace.proven:
		default:
			t.reportFFmpegFailure(stage, "hardware-proof-missing."+hints.Categories())
			return errFFmpegGPUNeeded
		}
	}
	if ctx.Err() == nil && (waitErr != nil || !errors.Is(parseErr, io.EOF)) {
		t.reportFFmpegFailure(stage, hints.Categories())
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
		if ctx.Err() == nil {
			t.reportFFmpegFailure("avi-header", "unavailable")
		}
		return err
	}
	if a.nv12 != t.nv12 {
		t.reportFFmpegFailure("avi-header", "pixel-format")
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
		if t.stats != nil && packet.frame == nil {
			t.stats.pcmRead.Add(int64(len(packet.pcm) / ffmpegBlockAlign))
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
