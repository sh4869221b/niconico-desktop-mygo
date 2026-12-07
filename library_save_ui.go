package main

import (
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

func (b *browser) startLibrarySaves(dispatch func(func())) {
	s := &librarySaveSession{}
	b.librarySaves = s
	s.queue = newLibrarySaveQueue(b.libraryPath, func() {
		dispatch(func() { b.receiveLibrarySave(s, <-s.queue.results) })
	})
}

// mutateLibrary publishes state only after the worker has reread and saved it.
// The synchronous path also serves the isolated baseline measurement.
func (b *browser) mutateLibrary(edit func(*library) bool, complete func(changed, saved bool)) bool {
	if b.librarySaves == nil {
		changed, saved := b.changeLibrary(edit)
		if complete != nil {
			complete(changed, saved)
		}
		return true
	}
	return b.submitLibrarySave(librarySaveRequest{edit: edit, complete: complete})
}

func (b *browser) submitLibrarySave(request librarySaveRequest) bool {
	if b.closed || b.librarySessionEnding {
		return false
	}
	before := b.librarySaves.message
	accepted := b.librarySaves.submit(request)
	defer b.footerChanged()
	if accepted {
		// A different saver can still be draining after the library was
		// ready. Any newly accepted edit makes that previous answer stale.
		b.libraryCloseReady = false
	}
	if b.win != nil && (accepted || b.librarySaves.message != before) {
		// TODO(mygo 1.0): w.Invalidate() only repaints in 1.0, and runs no view again: keep what the view shows in signals, and set them (from a goroutine, in c.Post or w.Update)
		b.win.Invalidate()
	}
	return accepted
}

func (b *browser) receiveLibrarySave(s *librarySaveSession, result librarySaveResult) {
	if b.closed || b.librarySaves != s {
		return
	}
	wasFailed := s.failed
	s.receive(result)
	defer b.footerChanged()
	if result.err != nil {
		b.cancelAppSaveClose()
		if !wasFailed {
			b.statusAnnouncements = append(b.statusAnnouncements, s.message)
		}
	} else {
		if result.request.edit != nil && !result.unchangedSnapshot {
			b.data = result.library
			b.invalidateLibraryLists()
			b.forgetRemovedPlayerPreviousView()
		}
		if complete := result.request.complete; complete != nil {
			complete(result.changed, true)
		}
	}
	b.finishLibraryClose(s)
	if b.win != nil && !b.closed {
		// TODO(mygo 1.0): w.Invalidate() only repaints in 1.0, and runs no view again: keep what the view shows in signals, and set them (from a goroutine, in c.Post or w.Update)
		b.win.Invalidate()
	}
	if p := b.player; result.err == nil && !b.closed && p != nil && p.native != nil && !p.native.recorded {
		n := p.native
		if stream := n.stream; stream != nil && stream.Ready() && !stream.Preparing() {
			n.recorded = b.recordVideo(p, p.target, p.title)
		}
	}
}

func (b *browser) finishLibraryClose(s *librarySaveSession) {
	wasClosing := !s.closeBy.IsZero()
	if s.finishClose(time.Now()) {
		b.libraryCloseReady = true
	} else if wasClosing && s.closeBy.IsZero() {
		b.cancelAppSaveClose()
	}
	b.continueAppSaveClose()
}

func (b *browser) requestLibraryClose() bool {
	s := b.librarySaves
	if s == nil || b.closed || b.libraryCloseReady || b.librarySessionEnding {
		return true
	}
	if b.libraryClosePreparing {
		return false
	}
	if !s.failed && s.closeBy.IsZero() {
		b.libraryClosePreparing = true
		defer func() { b.libraryClosePreparing = false }()
		if p := b.player; p != nil && !b.flushPlayerProgress(p) {
			return false
		}
		if s.requestClose(time.Now()) {
			b.libraryCloseReady = true
			return true
		}
		deadline := s.closeBy
		if b.win != nil {
			time.AfterFunc(time.Until(deadline), func() {
				mygo.RunOnMain(func() {
					if !b.closed && s.closeBy == deadline {
						b.finishLibraryClose(s)
						if !b.closed {
							// TODO(mygo 1.0): w.Invalidate() only repaints in 1.0, and runs no view again: keep what the view shows in signals, and set them (from a goroutine, in c.Post or w.Update)
							b.win.Invalidate()
						}
					}
				})
			})
		}
	}
	if b.win != nil {
		b.win.Invalidate()
	}
	return false
}

func (b *browser) drawLibrarySaveStatus() {
	s := b.librarySaves
	if s == nil || s.pending == 0 {
		return
	}
	ui.Text(s.message).Role(ui.RoleStatus)
	// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if s.failed {
		ui.Button("保存を再試行").OnClick(func() { s.retry(); b.footerChanged() })
		// TODO(mygo 1.0): c.Invalidate is gone: change a signal, and what reads it updates (from a goroutine, in c.Post)
	}
}
