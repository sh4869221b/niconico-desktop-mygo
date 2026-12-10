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
	gpu := &ffmpegGPUDiagnostic{ordinal: 2}
	args, pipeline := gpu.decoderArgs(nil, "fps=60:start_time=0,format=bgra")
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
