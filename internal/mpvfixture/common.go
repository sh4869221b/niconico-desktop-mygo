//go:build mygo_experiment_mpv

package mpvfixture

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
)

// OpenCommon generates the byte-comparable "high" arm of the FFmpeg
// experiment's 20s fixture. No filename, URL or encoder options are accepted.
func OpenCommon(ctx context.Context) (*Server, error) {
	dir, err := os.MkdirTemp("", "mygo-mpv720-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	args := []string{"-v", "error", "-nostdin", "-f", "lavfi", "-i", "color=c=maroon:s=1280x720:r=60:d=20",
		"-itsoffset", "0", "-f", "lavfi", "-i", `aevalsrc=if(lt(mod(t\,1)\,0.1)\,0.18*sin(2*PI*880*t)\,0):s=48000:d=20`,
		"-vf", "drawbox=color=white:t=fill:enable='lt(mod(t,1),0.1)'", "-c:v", "libx264", "-preset", "veryfast",
		"-threads:v", "2", "-g", "120", "-sc_threshold", "0", "-pix_fmt", "yuv420p", "-c:a", "aac", "-b:a", "128k",
		"-f", "hls", "-hls_segment_type", "fmp4", "-hls_time", "2", "-hls_playlist_type", "vod", "index.m3u8"}
	cmd := exec.CommandContext(ctx, "ffmpeg", args...)
	cmd.Dir = dir
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("generating 720p60 fixture: %w", err)
	}
	names := []string{"index.m3u8", "init.mp4"}
	for i := range 10 {
		names = append(names, fmt.Sprintf("index%d.m4s", i))
	}
	slices.Sort(names)
	hash := sha256.New()
	assets := make(map[string][]byte, len(names)+1)
	for _, name := range names {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			return nil, err
		}
		fmt.Fprintf(hash, "%s %x\n", name, sha256.Sum256(data))
		assets["/"+name] = data
	}
	assets["/master.m3u8"] = assets["/index.m3u8"]
	return serveAssets(assets, fmt.Sprintf("%x", hash.Sum(nil)))
}
