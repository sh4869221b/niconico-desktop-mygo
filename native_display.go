package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/sh4869221b/niconico-desktop-mygo/internal/settingsfile"
	"github.com/sh4869221b/niconico-mygo-shared/danmaku"
	"github.com/sh4869221b/niconico-mygo-shared/mygo/ui"
)

type danmakuFontSize int

var danmakuRates = []int{0, 30, 60, 120}

func (s danmakuFontSize) valid() bool { return danmaku.ValidFontSize(int(s)) }

func (s danmakuFontSize) effective() danmakuFontSize {
	return danmakuFontSize(danmaku.EffectiveFontSize(int(s)))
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
	DanmakuFPS        int    `json:"danmakuFPS,omitempty"`
	Danmaku           string `json:"danmaku"`
	HideComments      bool   `json:"hideComments"`
	ShowOverview      bool   `json:"showOverview"`
	HideHeatmap       bool   `json:"hideHeatmap,omitempty"`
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
	if !slices.Contains(danmakuRates, prefs.DanmakuFPS) {
		prefs.DanmakuFPS = 0
	}
	return prefs, nil
}

func (b *browser) applyNativeDisplay(n *nativePlayer, reduceMotion bool) {
	n.cancelStartMetrics()
	n.danmaku.Prewarm.Reset()
	n.showComments = b.nativeDisplay.Danmaku == "show" || b.nativeDisplay.Danmaku != "hide" && !reduceMotion
	n.hideCommentPanel, n.showOverview = b.nativeDisplay.HideComments, b.nativeDisplay.ShowOverview
	n.follow.manual = b.nativeDisplay.StopCommentFollow
}

func (b *browser) saveNativeDisplay() {
	defer b.invalidateSettings()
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

func (b *browser) changeDanmakuFontSize(size danmakuFontSize) {
	b.danmakuFontSize = size
	if p := b.player; p != nil && p.native != nil {
		p.native.cancelStartMetrics()
		p.native.danmaku.setFontSize(size)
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

func (b *browser) drawNativeDisplaySettings(c *ui.Context) {
	names := []string{"OSの動きを減らす設定に合わせる", "表示", "非表示"}
	current := names[0]
	if b.nativeDisplay.Danmaku == "show" {
		current = names[1]
	} else if b.nativeDisplay.Danmaku == "hide" {
		current = names[2]
	}
	ui.Row(c).Wrap().Gap(8).Children(func() {
		ui.Text(c, "次の動画の弾幕")
		if ui.Select(c, &current, names).Label("弾幕の初期表示").Width(290).Changed() {
			b.nativeDisplay.Danmaku = "system"
			if current == names[1] {
				b.nativeDisplay.Danmaku = "show"
			} else if current == names[2] {
				b.nativeDisplay.Danmaku = "hide"
			}
			b.saveNativeDisplay()
		}
	})
	ui.Row(c).Wrap().Gap(8).AlignItems(ui.Center).Children(func() {
		ui.Text(c, "弾幕の描画上限")
		labels := []string{"ディスプレイ同期", "30 fps", "60 fps", "120 fps"}
		label := labels[max(0, slices.Index(danmakuRates, b.nativeDisplay.DanmakuFPS))]
		if ui.Select(c, &label, labels).Label("弾幕の描画上限").Width(210).Changed() {
			b.nativeDisplay.DanmakuFPS = danmakuRates[slices.Index(labels, label)]
			b.saveNativeDisplay()
			if p := b.player; p != nil && p.native != nil && p.win != nil {
				p.win.Invalidate()
			}
		}
	})
	showHeatmap := !b.nativeDisplay.HideHeatmap
	if ui.Checkbox(c, &showHeatmap, "独自プレーヤーのシークバーにコメント密度を表示").Changed() {
		b.nativeDisplay.HideHeatmap = !showHeatmap
		b.saveNativeDisplay()
		if p := b.player; p != nil && p.native != nil && p.win != nil {
			p.win.Invalidate()
		}
	}
	row := ui.Row(c.Key("danmaku-font-size")).Wrap().Gap(8).AlignItems(ui.Center)
	draft := ui.Local(row, "size", func() string { return strconv.Itoa(int(b.danmakuFontSize.effective())) })
	row.Children(func() {
		ui.Text(c, "独自プレーヤーの弾幕文字サイズ")
		input := ui.TextInput(c, draft).Label("標準コメントの文字サイズ").Keyboard(ui.KeyboardNumber).Width(64)
		ui.Text(c, "論理ピクセル")
		value, err := strconv.Atoi(strings.TrimSpace(*draft))
		size := danmakuFontSize(value)
		valid := err == nil && size.valid()
		apply := ui.Button(c, "適用").Label("弾幕の文字サイズを適用").Disabled(!valid)
		if valid && (apply.Clicked() || input.Submitted()) {
			b.changeDanmakuFontSize(size)
			*draft = strconv.Itoa(value)
		}
		if ui.Button(c, "標準に戻す").Label("弾幕の文字サイズを標準に戻す").Clicked() {
			b.changeDanmakuFontSize(danmaku.DefaultFontSize)
			*draft = strconv.Itoa(danmaku.DefaultFontSize)
		}
	})
	ui.Text(c, fmt.Sprintf("映像の高さが360論理ピクセルのときの標準コメントの文字サイズです（%d～%dの整数、既定%d）。映像の高さに合わせて拡縮し、big・smallにも反映します。", danmaku.MinFontSize, danmaku.MaxFontSize, danmaku.DefaultFontSize)).Wrap()
	if b.danmakuFontNotice != "" {
		ui.Text(c, b.danmakuFontNotice).Role(ui.RoleStatus).Wrap()
	}
	if b.nativeDisplayNotice != "" {
		ui.Text(c, b.nativeDisplayNotice).Wrap()
	}
}

// A hidden overlay drops layouts. The comment panel may still be visible,
// so keep any fetched rows and let the first visible surface start a fetch.
func (b *browser) toggleNativeDanmaku(p *playerWindow, n *nativePlayer) {
	n.showComments = !n.showComments
	n.danmaku.Prewarm.Reset()
	b.nativeDisplay.Danmaku = "hide"
	if n.showComments {
		b.nativeDisplay.Danmaku = "show"
		b.fetchVisibleNativeComments(p, n)
	} else {
		clear(n.danmaku.Layouts)
	}
	b.saveNativeDisplay()
}
