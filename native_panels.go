package main

import (
	"sort"

	"github.com/sh4869221b/niconico-mygo-shared/mygo/ui"
)

// The window is authoritative, including when MyGo restores it full screen.
type playerScreen interface {
	IsFullScreen() bool
	SetFullScreen(bool)
}

// Keep the normal visibility flags untouched. A quality switch can copy
// them and saving an unrelated display preference cannot persist a peek.
type fullScreenPanels struct {
	comments, overview bool
	manageNG           bool
	first, selected    int // original row IDs, before NG filtering
	focus              *ui.Handle
}

func (n *nativePlayer) commentsVisible() bool {
	if n.fullScreen != nil {
		return n.fullScreen.comments
	}
	return !n.hideCommentPanel
}

func (n *nativePlayer) overviewVisible() bool {
	if n.fullScreen != nil {
		return n.fullScreen.overview
	}
	return n.showOverview
}

func (b *browser) toggleCommentPanel(p *playerWindow, n *nativePlayer) {
	if f := n.fullScreen; f != nil {
		f.comments = !f.comments
	} else {
		n.hideCommentPanel = !n.hideCommentPanel
		b.nativeDisplay.HideComments = n.hideCommentPanel
		b.saveNativeDisplay()
	}
	n.follow.positioned = false
	if n.commentsVisible() {
		b.fetchVisibleNativeComments(p, n)
	}
}

func (b *browser) toggleOverview(n *nativePlayer) {
	if f := n.fullScreen; f != nil {
		f.overview = !f.overview
		return
	}
	n.showOverview = !n.showOverview
	b.nativeDisplay.ShowOverview = n.showOverview
	b.saveNativeDisplay()
}

func (n *nativePlayer) enterFullScreen(c *ui.Context) {
	f := &fullScreenPanels{manageNG: n.manageNG, first: -1, selected: -1}
	n.fullScreen = f
	if !n.hideCommentPanel {
		if first, last := n.commentList.Visible(); n.follow.manual && first <= last && first < len(n.commentRows) {
			f.first = n.commentRows[first]
		}
		if i := n.selectedComment; i >= 0 && i < len(n.commentRows) {
			f.selected = n.commentRows[i]
		}
	}
	switch {
	case n.overviewPanel.FocusWithin(c):
		f.focus = &n.overviewPanel
		n.overviewButton.Focus(c)
	case n.commentPanel.FocusWithin(c):
		switch {
		case n.commentList.Handle.FocusWithin(c):
			f.focus = &n.commentList.Handle
		case n.followButton.Focused(c):
			f.focus = &n.followButton
		default:
			f.focus = &n.ngButton
		}
		n.commentButton.Focus(c)
	}
}

func (n *nativePlayer) leaveFullScreen(c *ui.Context) {
	f := n.fullScreen
	n.fullScreen = nil
	n.manageNG = f.manageNG
	n.follow.positioned = false
	if n.stream == nil {
		return
	}
	// A local NG edit while the panels were hidden may have removed rows.
	if f.first >= 0 && n.follow.manual {
		if i := sort.SearchInts(n.commentRows, f.first); i < len(n.commentRows) && n.commentRows[i] == f.first {
			n.commentList.ScrollTo(i, ui.Start)
		}
	}
	if f.selected >= 0 {
		if i := sort.SearchInts(n.commentRows, f.selected); i < len(n.commentRows) && n.commentRows[i] == f.selected {
			n.commentList.Choose(i)
		}
	}
	switch {
	case f.focus == &n.commentList.Handle && len(n.commentRows) == 0:
		n.commentButton.Focus(c)
	case f.focus != nil:
		f.focus.Focus(c)
	case n.hideCommentPanel && n.commentPanel.FocusWithin(c):
		n.commentButton.Focus(c)
	case !n.showOverview && n.overviewPanel.FocusWithin(c):
		n.overviewButton.Focus(c)
	}
}
