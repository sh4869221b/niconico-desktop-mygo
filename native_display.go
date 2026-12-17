package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/sh4869221b/niconico-desktop-mygo/internal/settingsfile"
)

// Font sizes are logical pixels at a video height of 360 logical pixels.
const (
	minDanmakuFontSize     = 12
	defaultDanmakuFontSize = 26
	maxDanmakuFontSize     = 72
)

type danmakuFontSize int

func (s danmakuFontSize) valid() bool { return s >= minDanmakuFontSize && s <= maxDanmakuFontSize }

func (s danmakuFontSize) effective() danmakuFontSize {
	if !s.valid() {
		return defaultDanmakuFontSize
	}
	return s
}

// A bad optional size must not discard the saved player or quality.
func (s *danmakuFontSize) UnmarshalJSON(data []byte) error {
	value, err := strconv.Atoi(string(data))
	if err != nil {
		value = 0
	}
	*s = danmakuFontSize(value).effective()
	return nil
}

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
	n.cancelStartMetrics()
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

func (n *nativePlayer) setDanmakuFontSize(size danmakuFontSize) {
	n.cancelStartMetrics()
	n.danmaku.setFontSize(size)
	if revision := n.danmakuRevision; revision != nil {
		revision.Set(revision.Peek() + 1)
	}
}

func (b *browser) changeDanmakuFontSize(size danmakuFontSize) {
	b.danmakuFontSize = size
	if p := b.player; p != nil && p.native != nil {
		p.native.setDanmakuFontSize(size)
		if p.win != nil {
			p.win.Invalidate()
		}
	}
	if err := updatePlayback(b.playbackPath, func(prefs *playbackPreferences) { prefs.DanmakuFontSize = size }); err != nil {
		b.danmakuFontNotice = "弾幕の文字サイズを保存できませんでした。"
	} else {
		b.danmakuFontNotice = ""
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
	draft := ui.NewSignal(strconv.Itoa(int(b.danmakuFontSize.effective())))
	notice := ui.NewSignal(b.danmakuFontNotice)
	parse := func() (danmakuFontSize, bool) {
		value, err := strconv.Atoi(strings.TrimSpace(draft.Get()))
		size := danmakuFontSize(value)
		return size, err == nil && size.valid()
	}
	save := func(size danmakuFontSize) {
		b.changeDanmakuFontSize(size)
		draft.Set(strconv.Itoa(int(size)))
		notice.Set(b.danmakuFontNotice)
	}
	apply := func() {
		if size, ok := parse(); ok {
			save(size)
		}
	}
	ui.Row().Key("danmaku-font-size").Style(s.Wrap(true), s.Gap(8), s.Align(s.Center)).Children(func() {
		ui.Text("独自プレーヤーの弾幕文字サイズ")
		ui.TextInput(draft).Keyboard(ui.KeyboardNumber).OnSubmit(apply).Label("標準コメントの文字サイズ").Style(s.Width(64))
		ui.Text("論理ピクセル")
		ui.Button("適用").Label("弾幕の文字サイズを適用").Disabled(func() bool { _, ok := parse(); return !ok }).OnClick(apply)
		ui.Button("標準に戻す").Label("弾幕の文字サイズを標準に戻す").OnClick(func() { save(defaultDanmakuFontSize) })
	})
	ui.Text(fmt.Sprintf("映像の高さが360論理ピクセルのときの標準コメントの文字サイズです（%d～%dの整数、既定%d）。映像の高さに合わせて拡縮し、big・smallにも反映します。", minDanmakuFontSize, maxDanmakuFontSize, defaultDanmakuFontSize))
	ui.Show(func() bool { return notice.Get() != "" }, func() { ui.Text(notice).Role(ui.RoleStatus) })
	if b.nativeDisplayNotice != "" {
		ui.Text(b.nativeDisplayNotice)
	}
}
