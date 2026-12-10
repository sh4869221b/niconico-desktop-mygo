package main

import (
	"encoding/json"
	"errors"

	"github.com/egoist/mygo/ui"
	"github.com/sh4869221b/niconico-desktop-mygo/internal/settingsfile"
)

type playbackMode string

const (
	webPlayback    playbackMode = "webview"
	nativePlayback playbackMode = "native"
)

type playbackPreferences struct {
	Player           playbackMode    `json:"player"`
	NativeQuality    json.RawMessage `json:"nativeQuality,omitempty"`
	Backend          nativeBackend   `json:"nativeBackend,omitempty"`
	FFmpegExecutable string          `json:"ffmpegExecutable,omitempty"`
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

func (b *browser) drawPlaybackSettings(c *ui.Context) {
	b.applyPendingCommentNG(&b.settingsNG)
	ui.Column(c).FillWidth().Padding(8, 14).Gap(6).Children(func() {
		ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "再生プレーヤー").Bold()
			names := []string{"公式 WebView（既定）", "独自プレーヤー（試験版）"}
			current := names[0]
			if b.playMode == nativePlayback {
				current = names[1]
			}
			if ui.Select(c, &current, names).Label("再生プレーヤー").Width(235).Changed() {
				mode := webPlayback
				if current == names[1] {
					mode = nativePlayback
				}
				b.changePlayback(mode)
			}
			if b.playbackNotice != "" {
				ui.Text(c, b.playbackNotice).Wrap()
			}
		})
		ui.Text(c, "公式：公式の弾幕・コメント投稿・対応配信を利用できます。").Wrap()
		ui.Text(c, "独自：日本語弾幕と端末内のローカルNGを利用できます。コメント投稿や一部の配信には対応していません。").Wrap()
		ui.Text(c, "どちらも別ウィンドウで開きます。ここで選ぶ既定は次に開く動画から適用します。再生中の「公式 WebView で開く」はその動画だけの切替で、既定は変わりません。").Wrap()
		b.drawNativeBackendSettings(c)
		if ui.Button(c, "ローカルNG管理").Checked(b.settingsNG.manageNG).Clicked() {
			b.settingsNG.manageNG = !b.settingsNG.manageNG
		}
		if b.settingsNG.manageNG {
			ui.Text(c, "この端末のNG設定（公式プレーヤーには適用されません）").Wrap()
			if b.settingsNG.ngNotice != "" {
				ui.Text(c, b.settingsNG.ngNotice).Role(ui.RoleStatus).Wrap()
			}
			ui.Column(c).Height(180).FillWidth().Children(func() { b.drawCommentNG(c, &b.settingsNG) })
		}
		b.drawNativeDisplaySettings(c)
		b.drawHistorySettings(c)
		b.drawStorageSettings(c)
	})
}
