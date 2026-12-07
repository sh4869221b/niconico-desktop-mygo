package main

func (b *browser) focusRegionShortcut(back bool) {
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
		b.updateSidebar()
		return
	}
	b.contentFocus.Focus()
}
