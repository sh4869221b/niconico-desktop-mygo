package main

import (
	"fmt"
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

func (b *browser) changeLibrary(edit func(*library) bool) (changed, saved bool) {
	defer b.forgetRemovedPlayerPreviousView()
	defer b.invalidateLibraryLists()
	if b.storeWarning != "" {
		return edit(&b.data), false
	}
	latest, changed, err := persistLibraryEdits(b.libraryPath, b.pendingLibraryEdits, edit)
	if err != nil {
		changed = edit(&b.data)
		if changed {
			b.pendingLibraryEdits = append(b.pendingLibraryEdits, edit)
		}
		b.reportStatus("保存に失敗しました。次に登録や履歴を操作したときに再試行します。")
		return changed, false
	}
	b.pendingLibraryEdits = nil
	b.data = latest
	return changed, true
}

func (b *browser) updatePinTitle(raw, title string) {
	if e, ok := makeEntry(raw, title); ok && b.storeWarning == "" && (b.data.pinTitleUpdate(e) >= 0 || b.pendingPinAdds[e.URL] > 0 && e.Title != e.URL) {
		b.mutateLibrary(func(data *library) bool { return data.fillPinTitle(e) }, nil)
	}
}

func (b *browser) pinCurrent() {
	e, ok := makeEntry(b.current(), b.currentTitle())
	if !ok {
		return
	}
	if b.storeWarning != "" {
		b.reportStatus(b.storeWarning)
		return
	}
	var result pinResult
	layoutRevision := b.layoutRevision
	if b.mutateLibrary(func(data *library) bool {
		result = data.addPin(e)
		return result == pinAdded || result == pinRenamed
	}, func(_, saved bool) {
		if b.pendingPinAdds[e.URL] > 1 {
			b.pendingPinAdds[e.URL]--
		} else {
			delete(b.pendingPinAdds, e.URL)
		}
		if result == pinAdded && b.layoutRevision == layoutRevision {
			b.showLibrary = true
		}
		if !saved {
			return
		}
		switch result {
		case pinRenamed:
			b.reportStatus("登録済みの仮の名前を更新しました。")
		case pinDuplicate:
			b.reportStatus("登録済みです。")
		case pinAdded:
			b.reportStatus(e.Kind + "を登録しました。")
		case pinFull:
			b.reportStatus(fmt.Sprintf("登録は%d件までです。登録済みタブから不要な項目を削除してください。", libraryPinLimit))
			b.history, b.showLibrary = false, true
		}
	}) && b.librarySaves != nil {
		if b.pendingPinAdds == nil {
			b.pendingPinAdds = make(map[string]int)
		}
		b.pendingPinAdds[e.URL]++
	}
}
