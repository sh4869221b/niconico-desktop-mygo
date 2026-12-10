//go:build linux || (windows && (amd64 || arm64))

package video

import (
	"context"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestFFmpegGPURequiresConfiguredAdapterAndHardwareFrame(t *testing.T) {
	trace := newFFmpegGPUTrace(&ffmpegGPUDiagnostic{ordinal: 1, vendor: 0x8086, device: 0x46a8})
	for _, line := range []string{
		"[AVHWDeviceContext @ 0x10] Using device 1414:008c (software).\n",
		"[showinfo@mygo_hw @ 0x11] n:0 pts:0 fmt:yuv420p\n",
		"[showinfo@mygo_hw @ 0x11] config fmt:d3d11\n",
		"[some other filter @ 0x12] n:0 pts:0 fmt:d3d11\n",
		strings.Repeat("X", 4096) + "[showinfo@mygo_hw @ 0x11] n:0 pts:0 fmt:d3d11\n",
	} {
		trace.Write([]byte(line))
	}
	select {
	case <-trace.proven:
		t.Fatal("accepted an unrelated adapter or a software frame")
	default:
	}
	trace.Write([]byte("[AVHWDeviceContext @ 0x10] Using device 8086:46"))
	trace.Write([]byte("a8 (Intel).\r\n"))
	if !trace.adapter || trace.frame {
		t.Fatal("did not distinguish the selected adapter and decoded frames")
	}
	trace.Write([]byte("[showinfo@mygo_hw @ 0x11] n: 0 pts:0 fmt:d3d11\n"))
	if err := trace.confirm(t.Context()); err != nil {
		t.Fatal(err)
	}
	other := newFFmpegGPUTrace(&ffmpegGPUDiagnostic{vendor: 0x8086, device: 0x46a8})
	other.Write([]byte("[showinfo@mygo_hw @ 0x11] n: 0 pts:0 fmt:d3d11\n"))
	select {
	case <-other.proven:
		t.Fatal("accepted hardware frames without an adapter match")
	default:
	}
}

func TestFFmpegGPUFilterCannotAcceptSoftwareVideo(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("this negative filter test uses an installed FFmpeg")
	}
	gpu := &ffmpegGPUDiagnostic{ordinal: 2, proofAll: true}
	args, pipeline := gpu.decoderArgs(nil, "", "fps=60:start_time=0,format=bgra")
	if !strings.Contains(strings.Join(args, " "), "-hwaccel:v:0 d3d11va -hwaccel_device:v:0 mygo -hwaccel_output_format:v:0 d3d11 -c:v:0 h264") ||
		!strings.HasPrefix(pipeline, "showinfo@mygo_hw=checksum=0,hwdownload,format=nv12,") {
		t.Fatalf("unexpected GPU decoder route: %v, %q", args, pipeline)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	cmd := ffmpegCommand(ctx, ffmpeg, "-v", "error", "-nostdin", "-f", "lavfi", "-i", "color=red:s=64x64:r=60:d=1")
	cmd.Args = append(cmd.Args, "-vf", pipeline, "-frames:v", "1", "-f", "rawvideo", "pipe:1")
	out, err := cmd.Output()
	if err == nil || len(out) != 0 || ctx.Err() != nil {
		t.Fatalf("CPU frame got through the download-only route: output bytes=%d, error=%v, ctx=%v", len(out), err, ctx.Err())
	}
}

func TestFFmpegGPUFirstProofKeepsTheFullPlaybackArm(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("this graph test uses an installed FFmpeg")
	}
	_, graph := (&ffmpegGPUDiagnostic{}).decoderArgs(nil, "", "format=nv12")
	// Use a CPU input to test the topology only; the real playback arm
	// retains hwdownload and rejects software frames in the test above.
	graph = strings.Replace(graph, "hwdownload,format=nv12,", "", 1)
	cmd := exec.CommandContext(t.Context(), ffmpeg, "-hide_banner", "-loglevel", "info",
		"-f", "lavfi", "-i", "color=red:s=64x64:r=10:d=1", "-vf", graph,
		"-c:v", "rawvideo", "-threads:v", "1", "-f", "rawvideo", "pipe:1")
	var log strings.Builder
	cmd.Stderr = &log
	out, err := cmd.Output()
	if err != nil || len(out) != 10*64*64*3/2 {
		t.Fatalf("first-frame proof cut the playback arm: %d bytes, %v, %s", len(out), err, log.String())
	}
	if strings.Count(log.String(), "fmt:yuv420p") != 1 {
		t.Fatal("expected exactly one source frame in the proof arm")
	}
}

func TestFFmpegGPUSeekTrimPrecedesProofAndDownload(t *testing.T) {
	const trim = "trim=start=176.75"
	const rest = "setpts=PTS-176.75/TB,fps=60:start_time=0,format=nv12"
	for _, all := range []bool{false, true} {
		g := &ffmpegGPUDiagnostic{proofAll: all}
		_, graph := g.decoderArgs(nil, trim, rest)
		if !strings.HasPrefix(graph, trim+",") || !strings.HasSuffix(graph, "hwdownload,format=nv12,"+rest) ||
			strings.Index(graph, "showinfo@mygo_hw") > strings.Index(graph, "hwdownload") {
			t.Fatalf("seek lost the post-trim D3D11 proof or changed timing filters: %s", graph)
		}
	}
}

func TestFFmpegGPUTraceRetainsIntegerSeekTimestamp(t *testing.T) {
	g := &ffmpegGPUDiagnostic{vendor: 0x8086, device: 0x46d4}
	trace := newFFmpegGPUTrace(g)
	trace.inspect("[AVHWDeviceContext @ 0x11] Using device 8086:46d4 (Intel Graphics).")
	trace.inspect("[showinfo@mygo_hw @ 0x12] config in time_base: 1/15360, frame_rate: 60/1")
	trace.inspect("[showinfo@mygo_hw @ 0x12] n:   0 pts: 2714947 pts_time:176.754 fmt:d3d11")
	want := time.Duration(2714947 * int64(time.Second) / 15360)
	if !trace.firstPTSValid || trace.firstPTS != want {
		t.Fatalf("parsed rounded timestamp instead of original ticks: %s, valid=%t", trace.firstPTS, trace.firstPTSValid)
	}
}
