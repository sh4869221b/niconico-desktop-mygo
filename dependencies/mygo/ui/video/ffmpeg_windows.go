//go:build mygo_ffmpeg && windows && (amd64 || arm64)

package video

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"github.com/egoist/mygo/ui"
)

var ffmpegWindowsWorkers sync.WaitGroup

func init() {
	setFFmpegProcessOptions = func(cmd *exec.Cmd) {
		const createNoWindow = 0x08000000
		cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: createNoWindow}
	}
}

// OpenFFmpegWASAPI opens the app's loopback relay with a user-supplied FFmpeg
// tool directory and sends decoded sound to the default WASAPI endpoint.
func OpenFFmpegWASAPI(input, directory string) (*ui.VideoPlayer, error) {
	if !isFFmpegLoopback(input) {
		return nil, errors.New("FFmpeg needs an HTTP relay on 127.0.0.1")
	}
	if !filepath.IsAbs(directory) {
		return nil, errors.New("NICONICO_FFMPEG_DIR に FFmpeg の bin ディレクトリを絶対パスで指定してください。")
	}
	tools := ffmpegTools{
		decoder: filepath.Join(directory, "ffmpeg.exe"),
		probe:   filepath.Join(directory, "ffprobe.exe"),
	}
	for _, p := range []string{tools.decoder, tools.probe} {
		if info, err := os.Stat(p); err != nil || !info.Mode().IsRegular() {
			return nil, errors.New("指定のディレクトリに ffmpeg.exe と ffprobe.exe が必要です。")
		}
	}
	e := newFFmpegEngine(input, tools, openFFmpegWASAPI)
	e.workers = &ffmpegWindowsWorkers
	return ui.NewEngineVideoPlayer(e), nil
}

// WaitFFmpegWASAPICleanup gives cancelled decoders a chance to finish after
// the application's windows have closed and the UI loop has stopped.
func WaitFFmpegWASAPICleanup() {
	done := make(chan struct{})
	go func() {
		ffmpegWindowsWorkers.Wait()
		close(done)
	}()
	timer := time.NewTimer(2 * time.Second)
	defer timer.Stop()
	select {
	case <-done:
	case <-timer.C:
	}
}
