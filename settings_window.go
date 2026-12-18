package main

import (
	"time"

	"github.com/sh4869221b/niconico-mygo-shared/mygo"
	"github.com/sh4869221b/niconico-mygo-shared/mygo/ui"
)

// A top-level window can sit beside the search results without covering
// them as an owned window would on Windows. The main window closes it.
func (b *browser) openSettingsWindow() {
	if b.closed || b.win == nil {
		return
	}
	if w := b.settingsWindow; w != nil {
		if w.IsMinimized() {
			w.Restore()
		}
		w.Show()
		w.Focus()
		return
	}
	w := mygo.NewWindow(mygo.WindowOptions{
		Title: appName + " · 設定", StateKey: "settings",
		Width: 720, Height: 680, MinWidth: 480, MinHeight: 360,
		Content: ui.View(b.drawSettingsWindow),
	})
	b.settingsWindow = w
	b.win.Invalidate()
	_ = w.SetIcon(appIconPNG)
	returnFocus := false
	w.OnClose(func(*mygo.CloseEvent) { returnFocus = w.IsFocused() })
	w.OnClosed(func() {
		if b.settingsWindow != w {
			return
		}
		b.settingsWindow = nil
		b.historySettingsChecked = time.Time{}
		b.historyErasePending = nil
		b.storageOpen = false
		b.settingsNG.manageNG = false
		if b.closed {
			return
		}
		b.win.Invalidate()
		if returnFocus && !b.win.IsMinimized() {
			b.settingsButton.Focus()
			b.win.Focus()
		}
	})
}

func (b *browser) invalidateSettings() {
	if !b.closed && b.settingsWindow != nil {
		b.settingsWindow.Invalidate()
	}
}

func (b *browser) drawSettingsWindow(c *ui.Context) {
	c.SetTheme(b.settingsTheme.theme(c.Theme()))
	ui.Column(c).Fill().Background(c.Theme().Background).Children(func() {
		ui.Row(c).FillWidth().Background(c.Theme().Surface).Padding(8, 14).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "設定").Bold().Grow(1)
			if iconButton(c, ui.Button(c, ""), closeSettingsIcon, "閉じる", "設定を閉じる（Esc）").Clicked() || c.Shortcut(0, ui.KeyEscape) {
				if w := b.settingsWindow; w != nil {
					go mygo.RunOnMain(w.Close)
				}
			}
		})
		ui.Scroll(c.Key("settings-panel")).FillWidth().Grow(1).MinHeight(0).Children(func() {
			b.drawPlaybackSettings(c)
		})
	})
}
