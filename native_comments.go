package main

import (
	"sort"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type commentNGEdit struct {
	author commentAuthor
	block  bool
}

type commentFollow struct {
	manual, positioned bool
	lastRow            int
	lastAt             time.Duration
	lastScroll         time.Time
}

func (f *commentFollow) row(at time.Duration, comments []timedComment, rows []int) (int, bool) {
	if f.manual || len(rows) == 0 {
		return 0, false
	}
	ms := at.Milliseconds()
	end := sort.Search(len(rows), func(i int) bool { return comments[rows[i]].VposMs > ms })
	row := 0
	if end > 0 {
		group := comments[rows[end-1]].VposMs
		row = sort.Search(end, func(i int) bool { return comments[rows[i]].VposMs >= group })
	}
	if f.positioned && f.lastRow == row {
		return 0, false
	}
	f.positioned, f.lastRow = true, row
	return row, true
}

// Rebuild both views only when the comment response or the local NG list changes.
func (n *nativePlayer) applyCommentNG(blocked map[commentAuthor]bool) {
	n.commentRows = n.commentRows[:0]
	for i, row := range n.allComments {
		if !blocked[row.author] {
			n.commentRows = append(n.commentRows, i)
		}
	}
	// The overlay reads the source cues directly when nothing is blocked.
	// Only the separate buffer can be overwritten by a later NG edit.
	if len(blocked) == 0 {
		n.filteredCues = nil
		n.comments = n.allCues
	} else {
		filtered := n.filteredCues[:0]
		for _, cue := range n.allCues {
			if !blocked[cue.author] {
				filtered = append(filtered, cue)
			}
		}
		if len(filtered) < len(n.filteredCues) {
			clear(n.filteredCues[len(filtered):])
		}
		n.filteredCues, n.comments = filtered, filtered
	}
	n.danmaku.prewarm.reset()
	n.danmaku.cuesChanged = true
	n.follow.positioned = false
}

func (b *browser) submitCommentNGEdit(n *nativePlayer, edit commentNGEdit) {
	n.pendingNG = edit
	if b.commentNGSaves != nil {
		// Preserve the order of actions across windows without waiting for
		// the originating window to draw again.
		b.applyPendingCommentNG(n)
	}
}

func (b *browser) applyPendingCommentNG(n *nativePlayer) {
	edit := n.pendingNG
	if edit.author.ID == "" {
		return
	}
	n.pendingNG = commentNGEdit{}
	title := ""
	if b.player != nil {
		title = b.player.title
	}
	change := queuedCommentNGEdit{edit: edit, origin: n, title: title, at: time.Now()}
	if q := b.commentNGSaves; q != nil {
		if len(q.pending) >= maxPendingCommentNGEdits {
			n.ngNotice = "NG設定の保存を待っています。完了してから再試行してください。"
			return
		}
		n.ngNotice = "NG設定を保存しています…"
		q.pending = append(q.pending, change)
		b.startNextCommentNGSave()
		return
	}
	latest, err := change.save(b.commentNG.path)
	b.finishCommentNGSave(n, edit, latest, err)
}

func (b *browser) finishCommentNGSave(n *nativePlayer, edit commentNGEdit, latest commentNG, err error) {
	if err != nil {
		const message = "NG設定を保存できませんでした。"
		if n == nil {
			b.reportStatus(message)
		} else {
			n.ngNotice = message
		}
		b.invalidateCommentNGViews()
		return
	}
	b.commentNG = latest
	selected := 0
	if n != nil {
		if n.selectedComment >= 0 && n.selectedComment < len(n.commentRows) {
			selected = n.commentRows[n.selectedComment]
		}
		n.applyCommentNG(latest.blocked)
	}
	if b.player != nil && b.player.native != nil && b.player.native != n {
		b.player.native.applyCommentNG(latest.blocked)
	}
	b.invalidateCommentNGViews()
	if n == nil {
		return
	}
	if edit.block {
		next := min(sort.SearchInts(n.commentRows, selected), len(n.commentRows)-1)
		n.commentList.Choose(next)
		if next >= 0 {
			n.commentList.ScrollIntoView(next)
		}
		n.focusCommentList = len(n.commentRows) != 0
		n.ngNotice = "NGに登録しました。" + commentNGScope(edit.author)
	} else {
		n.ngNotice = "NGを解除しました。"
	}
}

func (b *browser) invalidateCommentNGViews() {
	if b.win != nil {
		b.win.Invalidate()
	}
	if b.player != nil && b.player.win != nil {
		b.player.win.Invalidate()
	}
}

func (b *browser) drawNativeComments(n *nativePlayer, at time.Duration) {
	c := ui.Current()
	ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(5), s.Align(s.Center)).Children(func() {
		label := "コメント一覧"
		switchLabel := "NG管理"
		if n.manageNG {
			label, switchLabel = "NGユーザー", "一覧に戻る"
		}
		ui.Text(label).Style(s.FontWeight(s.Bold), s.Grow(1), s.MinWidth(0))
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if !n.manageNG {
			action := "追従を停止"
			if n.follow.manual {
				action = "再生位置に追従"
			}
			// TODO(mygo 1.0): this handler changes n.follow.manual, b.nativeDisplay.StopCommentFollow, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			ui.Button(action).OnClick(func() {
				n.follow.manual = !n.follow.manual
				n.follow.positioned = false
				b.nativeDisplay.StopCommentFollow = n.follow.manual
				b.saveNativeDisplay()
			})
		}
		// TODO(mygo 1.0): this handler changes n.manageNG, n.follow.positioned, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
		ui.Button(switchLabel).OnClick(func() {
			n.manageNG = !n.manageNG
			n.follow.positioned = false
		})
	})
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if n.ngNotice != "" {
		ui.Text(n.ngNotice).Style(s.TextColor(s.Palette.TextMuted)).Role(ui.RoleStatus)
	}
	if n.manageNG {
		b.drawCommentNG(n)
		return
	}
	// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if n.commentsFailed && ui.Button("コメントを再取得").Disabled(n.commentsLoading).Clicked() {
		b.fetchNativeComments(b.player, n)
	}
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if len(n.commentRows) == 0 {
		msg := n.commentNotice
		if msg == "" {
			msg = "表示できるコメントはありません。"
		}
		ui.Text(msg).Style(s.TextColor(s.Palette.TextMuted))
		return
	}
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if n.commentNotice != "" {
		ui.Text(n.commentNotice).Style(s.TextColor(s.Palette.TextMuted))
	}
	if anchor := n.pendingCommentAnchor; anchor != nil {
		n.pendingCommentAnchor = nil
		if n.follow.manual {
			for i, index := range n.commentRows {
				row := n.allComments[index]
				if row.VposMs == anchor.position && row.Body == anchor.body && row.author == anchor.author {
					n.commentList.ScrollTo(i, s.Start)
					break
				}
			}
		}
	}
	n.commentList.Key = func(i int) any { return n.commentRows[i] }
	n.commentList.Selected = &n.selectedComment
	follow := &n.follow
	force := !follow.positioned || at < follow.lastAt || at-follow.lastAt > 250*time.Millisecond
	follow.lastAt = at
	if force || c.Now().Sub(follow.lastScroll) >= 100*time.Millisecond {
		if row, move := follow.row(at, n.allComments, n.commentRows); move {
			first, last := n.commentList.Visible()
			if force || row < first || row > first+(last-first)*2/3 {
				n.commentList.ScrollTo(row, s.Start)
				follow.lastScroll = c.Now()
			}
		}
	}
	group := int64(-1)
	if !follow.manual {
		group = reachedCommentGroup(at, n.allComments, n.commentRows)
	}
	// TODO(mygo 1.0): ui.List takes the items and a key in 1.0, not a *ListState: ui.List(items, func(it T) K { … }, func(it T, r ui.ListRow) { … }); what ListState held are the list's methods (.Select, .SelectMany, .FollowEnd, .RowHeight…)
	// TODO(mygo 1.0): HandleInput is gone: use OnPointer, OnPointerMove, OnKey, OnScroll and OnTouch
	ui.List(&n.commentList, len(n.commentRows), func(i int) {
		row := n.allComments[n.commentRows[i]]
		line := ui.Row().Style(s.Width(s.Fill), s.Align(s.Start), s.Padding(3, 4), s.Gap(6))
		// The list paints the selection behind this row's content.
		if i != n.selectedComment {
			if row.VposMs == group {
				// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
				line.Background(s.Palette.Selection)
			} else if i%2 == 0 {
				// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
				line.Background(s.Palette.Surface)
			}
		}
		line.ContextMenu(func(m *ui.Menu) {
			n.follow.manual = true
			if row.author.ID != "" {
				m.Item(commentNGScope(row.author)).Disabled(true)
				m.Separator()
			}
			if m.Item("このユーザーを NG").Disabled(row.author.ID == "" || b.commentNG.path == "").Chosen() {
				n.commentList.Choose(i)
				b.submitCommentNGEdit(n, commentNGEdit{row.author, true})
				// TODO(mygo 1.0): c.Invalidate is gone: change a signal, and what reads it updates (from a goroutine, in c.Post)
				c.Invalidate()
			}
		}).Children(func() {
			label := formatPlaybackTime(time.Duration(row.VposMs) * time.Millisecond)
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if row.VposMs == group {
				ui.Text("▶").Label("現在のコメント")
			}
			ui.Button(label).Key("comment-time").Label(label + "へ移動").Tooltip("このコメントの時刻へ移動（一時停止は保持）").Disabled(n.stream == nil).OnClick(func() {
				n.seek(time.Duration(row.VposMs)*time.Millisecond, "comment")
			})
			ui.Text(row.Body).Style(s.Grow(1), s.MinWidth(0))
		})
	}).Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Focusable().Label("コメント一覧の行").ObserveInput(func(ev ui.InputEvent) {
		switch ev.Kind {
		case ui.InputPointerDown:
			n.follow.manual = true
		case ui.InputKeyDown:
			switch ev.Key {
			case ui.KeyUp, ui.KeyDown, ui.KeyPageUp, ui.KeyPageDown, ui.KeyHome, ui.KeyEnd, ui.KeyContextMenu:
				n.follow.manual = true
			}
		}
	}).HandleInput(func(ev ui.InputEvent) bool {
		// TODO(mygo 1.0): this ui.InputKind is gone: use OnPointer (ui.PointerEvent), OnPointerMove, OnKey (ui.KeyEvent), OnScroll, OnPinch and OnTouch
		if ev.Kind == ui.InputScroll && ev.DY != 0 {
			n.follow.manual = true
		}
		return false
	})
	if n.focusCommentList && n.commentList.Focus() {
		n.focusCommentList = false
	}
}

func reachedCommentGroup(at time.Duration, comments []timedComment, rows []int) int64 {
	end := sort.Search(len(rows), func(i int) bool { return comments[rows[i]].VposMs > at.Milliseconds() })
	if end == 0 {
		return -1
	}
	return comments[rows[end-1]].VposMs
}

func (b *browser) drawCommentNG(n *nativePlayer) {
	c := ui.Current()
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if b.commentNG.path == "" {
		ui.Text("NG設定の保存先を利用できません。").Style(s.TextColor(s.Palette.TextMuted))
		return
	}
	entries := b.commentNG.entries
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if len(entries) == 0 {
		ui.Text("NGユーザーは登録されていません。").Style(s.TextColor(s.Palette.TextMuted))
		return
	}
	ui.List(nil, len(entries), func(i int) {
		author := entries[i]
		label := "ユーザーID " + author.ID
		if author.Video != "" {
			label = "匿名 " + author.Video + " / " + author.ID[len(author.ID)-8:]
		}
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6)).Children(func() {
			ui.Column().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
				ui.Text(label)
				ui.Text(commentNGScope(author))
				meta := b.commentNG.metadata[author]
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if meta.Title != "" {
					ui.Text("登録した動画: " + meta.Title)
				}
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if !meta.AddedAt.IsZero() {
					ui.Text("登録日: " + meta.AddedAt.Local().Format("2006-01-02"))
				}
			})
			ui.Button("解除").Label("解除 " + label).OnClick(func() {
				b.submitCommentNGEdit(n, commentNGEdit{author, false})
				// TODO(mygo 1.0): c.Invalidate is gone: change a signal, and what reads it updates (from a goroutine, in c.Post)
				c.Invalidate()
			})
		})
	}).Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill))
}

func commentNGScope(a commentAuthor) string {
	if a.Video != "" {
		return "この動画だけで非表示にします。匿名投稿者を別の動画とは結び付けません。"
	}
	return "この公開ユーザーIDをすべての動画で非表示にします。"
}
