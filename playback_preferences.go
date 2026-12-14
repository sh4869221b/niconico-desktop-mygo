package main

import (
	"encoding/json"
	"errors"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/sh4869221b/niconico-desktop-mygo/internal/settingsfile"
)

type playbackMode string

const (
	webPlayback    playbackMode = "webview"
	nativePlayback playbackMode = "native"
)

type playbackPreferences struct {
	Player          playbackMode    `json:"player"`
	NativeQuality   json.RawMessage `json:"nativeQuality,omitempty"`
	DanmakuFontSize danmakuFontSize `json:"danmakuFontSize,omitempty"`
}

func loadPlayback(path string) (playbackPreferences, error) {
	var prefs playbackPreferences
	err := settingsfile.ReadJSON(path, &prefs)
	if errors.Is(err, settingsfile.ErrMissing) {
		return playbackPreferences{Player: webPlayback}, nil
	}
	if err == nil && prefs.Player != nativePlayback && prefs.Player != webPlayback {
		err = errors.New("invalid player preference")
	}
	if err != nil {
		return playbackPreferences{Player: webPlayback}, err
	}
	return prefs, nil
}

var errReadPlayback = errors.New("could not read playback preferences")

func updatePlayback(path string, update func(*playbackPreferences)) error {
	return settingsfile.WithLock(path, func() error {
		prefs, err := loadPlayback(path)
		if err != nil {
			return errors.Join(errReadPlayback, err)
		}
		update(&prefs)
		data, err := json.MarshalIndent(prefs, "", "  ")
		if err != nil {
			return err
		}
		return settingsfile.Write(path, data)
	})
}

func (b *browser) changePlayback(m playbackMode) {
	if b.playbackBlocked {
		b.playbackNotice = "読めない再生設定は上書きしません。保存先と復旧を確認してください。"
		return
	}
	if b.playMode == m || m != webPlayback && m != nativePlayback {
		return
	}
	if err := updatePlayback(b.playbackPath, func(prefs *playbackPreferences) { prefs.Player = m }); err != nil {
		b.playbackNotice = "再生設定を保存できませんでした。"
		if errors.Is(err, errReadPlayback) {
			b.playbackBlocked = true
			b.playbackNotice = "読めない再生設定は上書きしません。保存先と復旧を確認してください。"
		}
		return
	}
	b.playMode = m
	b.playbackNotice = "保存しました。次に動画を開くと反映されます。"
}

func (b *browser) drawPlaybackSettings() {
	b.applyPendingCommentNG(&b.settingsNG)
	ui.Column().Style(s.Width(s.Fill), s.Padding(8, 14), s.Gap(6)).Children(func() {
		ui.Row().Style(s.Gap(10), s.Align(s.Center)).Children(func() {
			ui.Text("再生プレーヤー").Style(s.FontWeight(s.Bold))
			names := []string{"公式 WebView（既定）", "独自プレーヤー（試験版）"}
			current := names[0]
			if b.playMode == nativePlayback {
				current = names[1]
			}
			// TODO(mygo 1.0): ui.Select takes a signal in 1.0, not a pointer: keep current in a *ui.Signal and pass it
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			currentSignal := ui.NewSignal(current)
			ui.Select(currentSignal, names).Label("再生プレーヤー").Style(s.Width(235)).OnChange(func() {
				mode := webPlayback
				if currentSignal.Peek() == names[1] {
					mode = nativePlayback
				}
				b.changePlayback(mode)
			})
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if b.playbackNotice != "" {
				ui.Text(b.playbackNotice)
			}
		})
		ui.Text("公式：公式の弾幕・コメント投稿・対応配信を利用できます。")
		ui.Text("独自：日本語弾幕と端末内のローカルNGを利用できます。コメント投稿や一部の配信には対応していません。")
		ui.Text("どちらも別ウィンドウで開きます。ここで選ぶ既定は次に開く動画から適用します。再生中の「公式 WebView で開く」はその動画だけの切替で、既定は変わりません。")
		// TODO(mygo 1.0): this handler changes b.settingsNG.manageNG, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
		if b.settingsNG.commentManage == nil {
			b.settingsNG.commentManage = ui.NewSignal(b.settingsNG.manageNG)
		}
		manage := b.settingsNG.commentManage
		ui.Button("ローカルNG管理").Checked(manage).OnClick(func() {
			b.settingsNG.manageNG = !manage.Peek()
			manage.Set(b.settingsNG.manageNG)
		})
		ui.Show(manage, func() {
			ui.Text("この端末のNG設定（公式プレーヤーには適用されません）")
			ui.Column().Style(s.Height(180), s.Width(s.Fill)).Children(func() { b.drawCommentNG(&b.settingsNG) })
		})
		b.drawNativeDisplaySettings()
		b.drawHistorySettings()
		b.drawStorageSettings()
	})
}
