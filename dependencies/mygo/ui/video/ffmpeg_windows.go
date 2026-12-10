//go:build windows && (amd64 || arm64)

package video

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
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

// FFmpegWASAPIInstalled checks the explicit local executable and its sibling
// probe without searching PATH. OpenFFmpegWASAPI also checks before opening.
func FFmpegWASAPIInstalled(executable string) error {
	_, err := installedFFmpegTools(executable)
	return err
}

func installedFFmpegTools(executable string) (ffmpegTools, error) {
	if executable == "" {
		return ffmpegTools{}, errors.New("設定でインストール済みの ffmpeg.exe を選択してください。")
	}
	if !filepath.IsAbs(executable) || len(filepath.VolumeName(executable)) != 2 ||
		!strings.EqualFold(filepath.Base(executable), "ffmpeg.exe") {
		return ffmpegTools{}, errors.New("ローカルドライブにある ffmpeg.exe を絶対パスで選択してください。")
	}
	tools := ffmpegTools{decoder: executable, probe: filepath.Join(filepath.Dir(executable), "ffprobe.exe")}
	for _, p := range []string{tools.decoder, tools.probe} {
		if info, err := os.Stat(p); err != nil || !info.Mode().IsRegular() {
			return ffmpegTools{}, errors.New("選択先に ffmpeg.exe と ffprobe.exe の両方が必要です。")
		}
	}
	return tools, nil
}

// OpenFFmpegWASAPI opens the app's loopback relay using an installed FFmpeg
// and sends decoded sound to the default WASAPI endpoint.
func OpenFFmpegWASAPI(ctx context.Context, input, executable string) (*ui.VideoPlayer, error) {
	if !isFFmpegLoopback(input) {
		return nil, errors.New("FFmpeg needs an HTTP relay on 127.0.0.1")
	}
	tools, err := installedFFmpegTools(executable)
	if err != nil {
		return nil, err
	}
	e := newFFmpegEngine(ctx, input, tools, openFFmpegWASAPI)
	e.workers = &ffmpegWindowsWorkers
	return ui.NewEngineVideoPlayer(e), nil
}

// WaitFFmpegWASAPICleanup gives cancelled decoders a chance to finish after
// the application's windows have closed and the UI loop has stopped.
func WaitFFmpegWASAPICleanup() bool {
	done := make(chan struct{})
	go func() {
		ffmpegWindowsWorkers.Wait()
		close(done)
	}()
	timer := time.NewTimer(2 * time.Second)
	defer timer.Stop()
	select {
	case <-done:
		return true
	case <-timer.C:
		return false
	}
}
