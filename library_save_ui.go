package main

import (
	"time"

	"github.com/sh4869221b/niconico-mygo-shared/mygo"
	"github.com/sh4869221b/niconico-mygo-shared/mygo/ui"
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
	if accepted {
		// A different saver can still be draining after the library was
		// ready. Any newly accepted edit makes that previous answer stale.
		b.libraryCloseReady = false
	}
	if b.win != nil && (accepted || b.librarySaves.message != before) {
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
	b.invalidateSettings()
	if b.win != nil && !b.closed {
		b.win.Invalidate()
	}
	if p := b.player; result.err == nil && !b.closed && p != nil && p.win != nil && p.native != nil && !p.native.recorded {
		p.win.Invalidate()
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

func (b *browser) drawLibrarySaveStatus(c *ui.Context) {
	s := b.librarySaves
	if s == nil || s.pending == 0 {
		return
	}
	ui.Text(c, s.message).Role(ui.RoleStatus).Wrap()
	if s.failed && ui.Button(c, "保存を再試行").Clicked() {
		s.retry()
		c.Invalidate()
	}
}
