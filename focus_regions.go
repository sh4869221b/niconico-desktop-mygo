package main

import "github.com/egoist/mygo/ui"

func (b *browser) focusRegionShortcut() {
	c := ui.Current()
	// TODO(mygo 1.0): c.Shortcut is gone: use ui.Shortcut(mods, key, func() { … })
	back := c.Shortcut(ui.Shift, ui.KeyF6)
	if !back && !c.Shortcut(0, ui.KeyF6) {
		return
	}
	if b.official && !b.loginHelp {
		b.searchFocus.Focus()
		return
	}
	if b.libraryExpanded && (b.libraryRegion.FocusWithin() && !back || !b.libraryRegion.FocusWithin() && back) {
		b.focusResults()
		return
	}
	if b.contentRegion.FocusWithin() {
		if back && b.showLibrary {
			b.libraryFocus.Focus()
		} else {
			b.searchFocus.Focus()
		}
	} else if b.showLibrary && b.libraryRegion.FocusWithin() {
		if back {
			b.searchFocus.Focus()
		} else {
			b.contentFocus.Focus()
		}
	} else if back || !b.showLibrary {
		b.contentFocus.Focus()
	} else {
		b.libraryFocus.Focus()
	}
}

func (b *browser) focusResults() {
	if b.libraryExpanded {
		b.libraryExpanded = false
		b.focusContent = true
		return
	}
	b.contentFocus.Focus()
}
