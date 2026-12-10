package main

import (
	"context"
	"errors"
	"path/filepath"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/video"
)

type nativeBackend string

const (
	nativeBackendSystem nativeBackend = ""
	nativeBackendFFmpeg nativeBackend = "ffmpeg"
	systemBackendName                 = "Media Foundation"
	ffmpegBackendName                 = "FFmpeg / WASAPI"
)

type nativeBackendFixture struct {
	name string
	open func(context.Context, string, string) (*ui.VideoPlayer, error)
}

type nativeBackendSettings struct {
	kind       nativeBackend
	executable string
	fixture    *nativeBackendFixture
}

func (s nativeBackendSettings) name() string {
	if s.fixture != nil {
		return s.fixture.name
	}
	if s.kind == nativeBackendFFmpeg {
		return ffmpegBackendName
	}
	return systemBackendName
}

func (s nativeBackendSettings) quality(requested streamQuality) streamQuality {
	if s.kind == nativeBackendFFmpeg && requested == qualityAuto {
		return qualityEconomy
	}
	return requested
}

func (s nativeBackendSettings) check() error {
	if s.kind == nativeBackendFFmpeg {
		return checkNativeFFmpeg(s.executable)
	}
	return nil
}

func (s nativeBackendSettings) open(ctx context.Context, input string) (*ui.VideoPlayer, error) {
	if s.fixture != nil {
		return s.fixture.open(ctx, input, s.executable)
	}
	if s.kind == nativeBackendFFmpeg {
		return openNativeFFmpeg(ctx, input, s.executable)
	}
	return video.OpenURL(input)
}

func (s nativeBackendSettings) failure(message string, err error) string {
	if s.kind == nativeBackendFFmpeg {
		return s.name() + message + " " + err.Error()
	}
	return nativeDecoderFailure("Windows の動画再生機能"+message, err)
}

func (b *browser) saveNativeBackend(next nativeBackendSettings) {
	if next == b.nativeBackend {
		return
	}
	if err := updatePlayback(b.playbackPath, func(p *playbackPreferences) {
		p.Backend, p.FFmpegExecutable = next.kind, next.executable
	}); err != nil {
		b.nativeBackendNotice = "再生方式を保存できませんでした。設定を変更せず、保存先と復旧を確認してください。"
		if errors.Is(err, errReadPlayback) {
			b.playbackBlocked = true
		}
		return
	}
	b.nativeBackend = next
	b.nativeBackendNotice = "保存しました。次に開く動画から反映されます。"
}

func (b *browser) chooseNativeFFmpeg() {
	b.choosingNativeFFmpeg = true
	go mygo.RunOnMain(func() {
		defer func() {
			b.choosingNativeFFmpeg = false
			if !b.closed {
				b.win.Invalidate()
			}
		}()
		if b.closed {
			return
		}
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent: b.win, Title: "インストール済みの ffmpeg.exe を選択",
			DefaultPath: b.nativeBackend.executable,
			Filters:     []mygo.FileFilter{{Name: "Windows 実行ファイル", Extensions: []string{"exe"}}},
		})
		if b.closed {
			return
		}
		if err != nil {
			b.nativeBackendNotice = "ファイルを選択できませんでした。"
			return
		}
		if len(paths) == 0 {
			return
		}
		executable := filepath.Clean(paths[0])
		if err := checkNativeFFmpeg(executable); err != nil {
			b.nativeBackendNotice = err.Error()
			return
		}
		next := b.nativeBackend
		next.executable = executable
		b.saveNativeBackend(next)
	})
}

func (b *browser) drawNativeBackendSettings(c *ui.Context) {
	if !nativeFFmpegSupported {
		return
	}
	current := b.nativeBackend.name()
	ui.Row(c).FillWidth().Gap(8).Wrap().AlignItems(ui.Center).Children(func() {
		ui.Text(c, "独自プレーヤーの再生方式").Bold()
		if ui.Select(c, &current, []string{systemBackendName, ffmpegBackendName}).Label("独自プレーヤーの再生方式").Width(215).
			Disabled(b.playbackBlocked).Changed() {
			next := b.nativeBackend
			next.kind = nativeBackendSystem
			if current == ffmpegBackendName {
				next.kind = nativeBackendFFmpeg
			}
			b.saveNativeBackend(next)
		}
		if ui.Button(c, "ffmpeg.exe を選択").Disabled(b.win == nil || b.playbackBlocked || b.choosingNativeFFmpeg).Clicked() {
			b.chooseNativeFFmpeg()
		}
	})
	if b.nativeBackend.executable != "" {
		ui.Text(c, b.nativeBackend.executable).Wrap()
	} else if b.nativeBackend.kind == nativeBackendFFmpeg {
		ui.Text(c, "FFmpeg が未指定です。ffprobe.exe と同じフォルダーにある ffmpeg.exe を選んでください。").Wrap()
	}
	if b.nativeBackendNotice != "" {
		ui.Text(c, b.nativeBackendNotice).Wrap().Role(ui.RoleStatus)
	}
}
