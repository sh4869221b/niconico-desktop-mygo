package main

import "time"

const maxPendingCommentNGEdits = 32

type queuedCommentNGEdit struct {
	edit   commentNGEdit
	origin *nativePlayer // only examined by the UI thread
	title  string
	at     time.Time
}

func (edit queuedCommentNGEdit) save(path string) (commentNG, error) {
	latest := commentNG{path: path}
	err := latest.changeWithDetails(edit.edit.author, edit.edit.block, edit.title, edit.at)
	return latest, err
}

// The UI owns the queue. Each worker gets a single edit and reloads the
// current file under the existing lock before applying it.
type commentNGSaver struct {
	dispatch func(func())
	pending  []queuedCommentNGEdit
	running  bool
	closing  bool
}

func (b *browser) startCommentNGSaves(dispatch func(func())) {
	b.commentNGSaves = &commentNGSaver{dispatch: dispatch}
}

func (b *browser) startNextCommentNGSave() {
	q := b.commentNGSaves
	if q.running || len(q.pending) == 0 {
		return
	}
	change := q.pending[0]
	q.pending[0] = queuedCommentNGEdit{}
	q.pending = q.pending[1:]
	q.running = true
	path := b.commentNG.path
	go func() {
		latest, err := change.save(path)
		q.dispatch(func() {
			q.running = false
			if b.closed {
				q.pending = nil
				return
			}
			n := change.origin
			if n != &b.settingsNG && (b.player == nil || b.player.native != n) {
				n = nil
			}
			b.finishCommentNGSave(n, change.edit, latest, err)
			if err != nil && q.closing {
				q.closing = false
				b.cancelAppSaveClose()
				b.reportSaveCloseError("NG設定を保存できなかったため、終了を中止しました。")
			}
			if q.closing && len(q.pending) == 0 {
				q.closing = false
				b.continueAppSaveClose()
				return
			}
			b.startNextCommentNGSave()
		})
	}()
}

func (b *browser) requestCommentNGClose() bool {
	q := b.commentNGSaves
	if q == nil || b.closed || b.librarySessionEnding {
		return true
	}
	q.closing = q.running || len(q.pending) != 0
	return !q.closing
}
