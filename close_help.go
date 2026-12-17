package main

import (
	"bytes"
	"os"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/sh4869221b/niconico-desktop-mygo/internal/settingsfile"
)

func loadCloseHelp(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	var data [65]byte
	n, _ := f.Read(data[:])
	return bytes.Equal(bytes.TrimSpace(data[:n]), []byte(`{"acknowledged":true}`))
}

func (b *browser) drawCloseHelp() {
	if b.closeHelpAcknowledged {
		return
	}
	ui.Row().Style(s.Width(s.Fill), s.Padding(6, 10), s.Gap(8), s.Align(s.Center)).Children(func() {
		ui.Text("メインウィンドウを閉じると再生も終了します。動画だけを見たいときはメインを最小化してください。").Style(s.Grow(1), s.MinWidth(0)).Role(ui.RoleStatus)
		// TODO(mygo 1.0): this handler changes b.closeHelpAcknowledged, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
		ui.Button("理解しました").OnClick(func() {
			if b.closeHelpPath != "" && settingsfile.Write(b.closeHelpPath, []byte(`{"acknowledged":true}`)) == nil {
				b.closeHelpAcknowledged = true
				if b.closeHelpVisible != nil {
					b.closeHelpVisible.Set(false)
				}
			} else {
				b.reportStatus("説明の確認状態を保存できませんでした。")
			}
		})
	})
}
