package main

import "github.com/sh4869221b/niconico-mygo-shared/mygo/ui"

// Keep the paths independent of symbol fonts. ui.Icon inherits the button's
// foreground (including the primary and disabled styles) in both themes.
func controlGlyph(path string) *ui.SVG {
	return ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" width="24" height="24"><path fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" d="` + path + `"/></svg>`))
}

const (
	searchPath  = "M17 10a7 7 0 1 1-14 0 7 7 0 1 1 14 0 M15 15l6 6"
	speakerPath = "M3 9h4l5-4v14l-5-4H3z"
)

var (
	backIcon           = controlGlyph("M15 5l-7 7 7 7")
	forwardIcon        = controlGlyph("M9 5l7 7-7 7")
	refreshIcon        = controlGlyph("M20 9a8 8 0 1 0 0 6 M20 4v5h-5")
	homeIcon           = controlGlyph("M2 11l10-9 10 9 M5 9v12h5v-7h4v7h5V9")
	searchIcon         = controlGlyph(searchPath)
	activeSearchIcon   = controlGlyph(searchPath + " M7 10l2 2 4-4")
	settingsIcon       = controlGlyph("M10 2h4l.6 2.6 2 .9 2.3-1.4 2.8 4.8-2.3 1.6v3l2.3 1.6-2.8 4.8-2.3-1.4-2 .9L14 22h-4l-.6-2.6-2-.9-2.3 1.4-2.8-4.8 2.3-1.6v-3L2.3 8.9l2.8-4.8 2.3 1.4 2-.9z M15 12a3 3 0 1 1-6 0 3 3 0 1 1 6 0")
	closeSettingsIcon  = controlGlyph("M5 5l14 14 M19 5L5 19")
	playIcon           = controlGlyph("M6 4l13 8-13 8z")
	pauseIcon          = controlGlyph("M8 5v14 M16 5v14")
	volumeIcon         = controlGlyph(speakerPath + " M16 9q3 3 0 6 M19 6q6 6 0 12")
	mutedIcon          = controlGlyph(speakerPath + " M16 9l6 6 M22 9l-6 6")
	fullscreenIcon     = controlGlyph("M3 9V3h6 M15 3h6v6 M21 15v6h-6 M9 21H3v-6")
	exitFullscreenIcon = controlGlyph("M9 3v6H3 M15 3v6h6 M21 15h-6v6 M3 15h6v6")
)

func iconButton(c *ui.Context, button ui.Element, icon *ui.SVG, name, hint string) ui.Element {
	t := c.Theme()
	side := t.Rem(1.35)
	return button.Label(name).Tooltip(hint).Padding(t.Space(1.5)).Shrink(0).Children(func() {
		ui.Icon(c, icon).Size(side, side)
	})
}

func playbackButton(c *ui.Context, playing bool) ui.Element {
	if playing {
		return iconButton(c, ui.Button(c, ""), pauseIcon, "一時停止", "一時停止（Space）")
	}
	return iconButton(c, ui.Button(c, ""), playIcon, "再生", "再生（Space）")
}

func fullscreenButton(c *ui.Context, fullscreen bool) ui.Element {
	button := ui.Button(c, "").Checked(fullscreen)
	if fullscreen {
		return iconButton(c, button, exitFullscreenIcon, "全画面を解除", "全画面を解除（F11 / Esc）")
	}
	return iconButton(c, button, fullscreenIcon, "全画面", "全画面（F11）")
}

func muteButton(c *ui.Context, muted bool) ui.Element {
	button := ui.Button(c, "").Checked(muted)
	if muted {
		return iconButton(c, button, mutedIcon, "ミュート解除", "ミュート解除（M）")
	}
	return iconButton(c, button, volumeIcon, "ミュート", "ミュート（M）")
}
