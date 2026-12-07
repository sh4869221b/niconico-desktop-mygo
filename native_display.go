package main

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/sh4869221b/niconico-desktop-mygo/internal/settingsfile"
)

type nativeDisplayPreferences struct {
	Danmaku           string `json:"danmaku"`
	HideComments      bool   `json:"hideComments"`
	ShowOverview      bool   `json:"showOverview"`
	StopCommentFollow bool   `json:"stopCommentFollow,omitempty"`
}

func (b *browser) nativeDisplayPath() string {
	if b.playbackPath == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(b.playbackPath), "native-display.json")
}

func loadNativeDisplay(path string) (nativeDisplayPreferences, error) {
	var prefs nativeDisplayPreferences
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return prefs, nil
	}
	if err != nil {
		return prefs, err
	}
	defer f.Close()
	err = json.NewDecoder(io.LimitReader(f, 4096)).Decode(&prefs)
	if err != nil || prefs.Danmaku != "" && prefs.Danmaku != "system" && prefs.Danmaku != "show" && prefs.Danmaku != "hide" {
		return nativeDisplayPreferences{}, errors.New("invalid display preferences")
	}
	return prefs, nil
}

func (b *browser) applyNativeDisplay(n *nativePlayer, reduceMotion bool) {
	n.danmaku.prewarm.reset()
	n.showComments = b.nativeDisplay.Danmaku == "show" || b.nativeDisplay.Danmaku != "hide" && !reduceMotion
	n.hideCommentPanel, n.showOverview = b.nativeDisplay.HideComments, b.nativeDisplay.ShowOverview
	n.follow.manual = b.nativeDisplay.StopCommentFollow
}

func (b *browser) saveNativeDisplay() {
	data, err := json.Marshal(b.nativeDisplay)
	if err == nil && b.nativeDisplayPath() != "" {
		err = settingsfile.Write(b.nativeDisplayPath(), data)
	} else {
		err = errors.New("no settings path")
	}
	if err != nil {
		b.nativeDisplayNotice = "表示設定を保存できませんでした。"
	} else {
		b.nativeDisplayNotice = ""
	}
}

func (b *browser) drawNativeDisplaySettings() {
	names := []string{"OSの動きを減らす設定に合わせる", "表示", "非表示"}
	current := names[0]
	if b.nativeDisplay.Danmaku == "show" {
		current = names[1]
	} else if b.nativeDisplay.Danmaku == "hide" {
		current = names[2]
	}
	ui.Row().Style(s.Wrap(true), s.Gap(8)).Children(func() {
		ui.Text("次の動画の弾幕")
		// TODO(mygo 1.0): ui.Select takes a signal in 1.0, not a pointer: keep current in a *ui.Signal and pass it
		// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		currentSignal := ui.NewSignal(current)
		ui.Select(currentSignal, names).Label("弾幕の初期表示").Style(s.Width(290)).OnChange(func() {
			b.nativeDisplay.Danmaku = "system"
			if currentSignal.Peek() == names[1] {
				b.nativeDisplay.Danmaku = "show"
			} else if currentSignal.Peek() == names[2] {
				b.nativeDisplay.Danmaku = "hide"
			}
			b.saveNativeDisplay()
		})
	})
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if b.nativeDisplayNotice != "" {
		ui.Text(b.nativeDisplayNotice)
	}
}
