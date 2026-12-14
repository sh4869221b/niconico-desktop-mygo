package main

import (
	"slices"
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
	n.cancelStartMetrics()
	n.filterCommentNG(blocked)
}

func (n *nativePlayer) filterCommentNG(blocked map[commentAuthor]bool) {
	// A single NG entry can be compared directly.
	var single commentAuthor
	var enabled bool
	if len(blocked) == 1 {
		for author, on := range blocked {
			single, enabled = author, on
		}
	}
	isBlocked := func(a commentAuthor) bool {
		if len(blocked) == 1 {
			return enabled && a == single
		}
		return blocked[a]
	}
	// The list and the overlay have different orders. Mark the hidden
	// rows once so the overlay never hashes an author a second time.
	var hidden [(nativeCommentLimit + 63) / 64]uint64
	n.commentRows = slices.Grow(n.commentRows[:0], len(n.allComments))
	if len(blocked) == 0 {
		n.commentRows = n.commentRows[:len(n.allComments)]
		for i := range n.commentRows {
			n.commentRows[i] = i
		}
	} else {
		for i := range n.allComments {
			if !isBlocked(n.allComments[i].author) {
				n.commentRows = append(n.commentRows, i)
			} else {
				hidden[i/64] |= 1 << (i % 64)
			}
		}
	}
	// The overlay reads the source cues directly when nothing is blocked.
	// Only the separate buffer can be overwritten by a later NG edit.
	if len(n.commentRows) == len(n.allComments) {
		n.filteredCues = nil
		n.comments = n.allCues
	} else {
		filtered := slices.Grow(n.filteredCues[:0], len(n.commentRows))
		// Copy whole surviving runs between blocked authors.
		start := 0
		for i := range n.allCues {
			if j := n.allCues[i].row; hidden[j/64]&(1<<(j%64)) != 0 {
				filtered = append(filtered, n.allCues[start:i]...)
				start = i + 1
			}
		}
		filtered = append(filtered, n.allCues[start:]...)
		if len(filtered) < len(n.filteredCues) {
			clear(n.filteredCues[len(filtered):])
		}
		n.filteredCues, n.comments = filtered, filtered
	}
	if !n.showComments || len(n.comments) == 0 {
		n.danmaku.invalidateLayout()
	} else {
		n.danmaku.rebuildLanes()
	}
	if n.danmakuRevision != nil {
		n.danmakuRevision.Set(n.danmakuRevision.Peek() + 1)
	}
	n.follow.positioned = false
	if n.commentItems != nil {
		n.commentItems.Set(slices.Clone(n.commentRows))
	}
}

func (b *browser) submitCommentNGEdit(n *nativePlayer, edit commentNGEdit) {
	n.pendingNG = edit
	// Apply the edit from the event. The saver queues writes in the
	// running app; the synchronous path also publishes the saved result.
	b.applyPendingCommentNG(n)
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
			n.setNGNotice("NG設定の保存を待っています。完了してから再試行してください。")
			return
		}
		n.setNGNotice("NG設定を保存しています…")
		q.pending = append(q.pending, change)
		b.startNextCommentNGSave()
		return
	}
	latest, err := change.save(b.commentNG.path)
	b.finishCommentNGSave(n, edit, latest, err)
}

func (b *browser) finishCommentNGSave(n *nativePlayer, edit commentNGEdit, latest commentNG, err error) {
	ui.Batch(func() { b.publishCommentNGSave(n, edit, latest, err) })
}

func (b *browser) publishCommentNGSave(n *nativePlayer, edit commentNGEdit, latest commentNG, err error) {
	if err != nil {
		const message = "NG設定を保存できませんでした。"
		if n == nil {
			b.reportStatus(message)
		} else {
			n.setNGNotice(message)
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
		n.selectedComment = next
		if n.commentSelection != nil {
			key := -1
			if next >= 0 {
				key = n.commentRows[next]
			}
			n.commentSelection.Set(key)
		}
		n.focusCommentList = next >= 0
		if n.focusCommentList && n.commentList != nil && n.commentList.Valid() {
			n.commentList.Reveal(next, 0, 24)
			n.commentList.Focus()
			n.focusCommentList = false
		}
		n.setNGNotice("NGに登録しました。" + commentNGScope(edit.author))
	} else {
		n.setNGNotice("NGを解除しました。")
	}
}

func (b *browser) invalidateCommentNGViews() {
	if b.ngRevision != nil {
		b.ngRevision.Set(b.ngRevision.Peek() + 1)
	}
	if b.win != nil {
		b.win.Invalidate()
	}
	if b.player != nil && b.player.win != nil {
		b.player.win.Invalidate()
	}
}

func (b *browser) drawNativeComments(n *nativePlayer, at time.Duration) {
	b.drawNativeCommentsAt(n, func() time.Duration {
		if n.stream != nil {
			return n.stream.Position()
		}
		return at
	})
}

func (b *browser) drawNativeCommentsAt(n *nativePlayer, position func() time.Duration) {
	if n.commentManual == nil {
		n.commentManual = ui.NewSignal(n.follow.manual)
	}
	if n.commentManage == nil {
		n.commentManage = ui.NewSignal(n.manageNG)
	}
	ui.DynamicOn(n.commentManage.Get, func(bool) { b.drawCommentPanel(n, position) })
}

func (b *browser) drawCommentPanel(n *nativePlayer, position func() time.Duration) {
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
			ui.Button(func() string {
				if n.commentManual.Get() {
					return "再生位置に追従"
				}
				return "追従を停止"
			}).OnClick(func() {
				n.setManualCommentFollow(!n.follow.manual)
				n.follow.positioned = false
				b.nativeDisplay.StopCommentFollow = n.follow.manual
				b.saveNativeDisplay()
			})
		}
		// TODO(mygo 1.0): this handler changes n.manageNG, n.follow.positioned, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
		ui.Button(switchLabel).OnClick(func() {
			n.manageNG = !n.manageNG
			n.commentManage.Set(n.manageNG)
			n.follow.positioned = false
		})
	})
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if n.ngNoticeSignal == nil {
		n.ngNoticeSignal = ui.NewSignal(n.ngNotice)
	}
	ui.Show(func() bool { return n.ngNoticeSignal.Get() != "" }, func() {
		ui.Text(n.ngNoticeSignal).Style(s.TextColor(s.Palette.TextMuted)).Role(ui.RoleStatus)
	})
	if n.manageNG {
		b.drawCommentNG(n)
		return
	}
	// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	metadata := n.metadataState()
	ui.Show(func() bool { metadata.Get(); return n.commentsFailed }, func() {
		ui.Button("コメントを再取得").Disabled(func() bool { metadata.Get(); return n.commentsLoading }).OnClick(func() {
			b.fetchNativeComments(b.player, n)
		})
	})
	if n.commentItems == nil {
		n.commentItems = ui.NewSignalFunc(slices.Clone(n.commentRows), slices.Equal)
		n.commentSelection = ui.NewSignal(-1)
	}
	ui.Text(func() string {
		metadata.Get()
		rows := n.commentItems.Get()
		if n.commentNotice == "" && len(rows) == 0 {
			return "表示できるコメントはありません。"
		}
		return n.commentNotice
	}).Style(s.TextColor(s.Palette.TextMuted))
	group := ui.NewMemo(func() int64 {
		if n.commentManual.Get() {
			return -1
		}
		return reachedCommentGroup(position(), n.allComments, n.commentItems.Get())
	})
	list := ui.List(n.commentItems, func(index int) int { return index }, func(index int, _ ui.ListRow) {
		row := n.allComments[index]
		line := ui.Row().Style(s.Width(s.Fill), s.Align(s.Start), s.Padding(3, 4), s.Gap(6),
			s.Dynamic(func() s.Attr {
				if n.commentSelection.Get() != index && row.VposMs == group.Get() {
					return s.Background(s.Palette.Selection)
				}
				if n.commentSelection.Get() != index && index%2 == 0 {
					return s.Background(s.Palette.Surface)
				}
				return s.Of()
			}))
		line.ContextMenu(func(m *ui.Menu) {
			n.setManualCommentFollow(true)
			if row.author.ID != "" {
				m.Item(commentNGScope(row.author)).Disabled(true)
				m.Separator()
			}
			m.Item("このユーザーを NG").Disabled(row.author.ID == "" || b.commentNG.path == "").OnClick(func() {
				n.commentSelection.Set(index)
				n.selectedComment = slices.Index(n.commentRows, index)
				b.submitCommentNGEdit(n, commentNGEdit{row.author, true})
			})
		}).Children(func() {
			label, action := n.commentTime(row.VposMs)
			ui.Show(func() bool { return row.VposMs == group.Get() }, func() {
				ui.Text("▶").Label("現在のコメント")
			})
			ui.Button(label).Key("comment-time").Label(action).Tooltip("このコメントの時刻へ移動（一時停止は保持）").Disabled(n.stream == nil).OnClick(func() {
				n.seek(time.Duration(row.VposMs)*time.Millisecond, "comment")
			})
			ui.Text(row.Body).Style(s.Grow(1), s.MinWidth(0))
		})
	}).Select(n.commentSelection).Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Label("コメント一覧の行")
	if n.commentScroll == nil {
		n.commentScroll = ui.NewScrollState()
	}
	list.TrackScroll(n.commentScroll)
	n.commentList = list
	ui.OnCleanup(func() {
		if n.commentList == list {
			n.commentList = nil
		}
	})
	list.OnPointer(func(ev ui.PointerEvent) {
		if ev.Kind == ui.PointerPress {
			n.setManualCommentFollow(true)
		}
	}).OnScroll(func(ev ui.ScrollEvent) bool {
		if ev.DY != 0 {
			n.setManualCommentFollow(true)
		}
		return false
	})
	ui.Watch(n.commentSelection.Get, func(key, _ int) {
		n.selectedComment = slices.Index(n.commentRows, key)
		if key >= 0 {
			n.setManualCommentFollow(true)
		}
	})
	ui.WatchFunc(func() time.Duration {
		n.commentManual.Get()
		n.commentItems.Get()
		return position()
	}, func(at, _ time.Duration) {
		if n.follow.manual {
			return
		}
		follow := &n.follow
		force := !follow.positioned || at < follow.lastAt || at-follow.lastAt > 250*time.Millisecond
		follow.lastAt = at
		if force || c.Now().Sub(follow.lastScroll) >= 100*time.Millisecond {
			if row, move := follow.row(at, n.allComments, n.commentRows); move {
				first, last := list.Visible()
				if force || row < first || row >= first+(last-first)*2/3 {
					list.ScrollTo(row, s.Start)
					follow.lastScroll = c.Now()
				}
			}
		}
	}, nil)
	if anchor := n.pendingCommentAnchor; anchor != nil {
		n.pendingCommentAnchor = nil
		if n.follow.manual {
			for i, index := range n.commentRows {
				row := n.allComments[index]
				if row.VposMs == anchor.position && row.Body == anchor.body && row.author == anchor.author {
					list.ScrollTo(i, s.Start)
					break
				}
			}
		}
	}
	if n.focusCommentList {
		list.Focus()
		n.focusCommentList = false
	}
}

func (n *nativePlayer) setNGNotice(message string) {
	n.ngNotice = message
	if n.ngNoticeSignal != nil {
		n.ngNoticeSignal.Set(message)
	}
}

func (n *nativePlayer) setManualCommentFollow(manual bool) {
	n.follow.manual = manual
	if n.commentManual != nil {
		n.commentManual.Set(manual)
	}
}

type commentTime struct {
	second        int64
	label, action string
}

// The visible rows reuse the same time button and accessible label
// over many frames. Cache only their displayed whole seconds. Seeking
// always uses the original millisecond position.
func (n *nativePlayer) commentTime(ms int64) (string, string) {
	second := max(ms, 0) / 1000
	item := &n.commentTimes[second%int64(len(n.commentTimes))]
	if item.second != second || item.label == "" {
		item.second = second
		item.label = formatPlaybackTime(time.Duration(second) * time.Second)
		item.action = item.label + "へ移動"
	}
	return item.label, item.action
}

func reachedCommentGroup(at time.Duration, comments []timedComment, rows []int) int64 {
	end := sort.Search(len(rows), func(i int) bool { return comments[rows[i]].VposMs > at.Milliseconds() })
	if end == 0 {
		return -1
	}
	return comments[rows[end-1]].VposMs
}

func (b *browser) drawCommentNG(n *nativePlayer) {
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if b.commentNG.path == "" {
		ui.Text("NG設定の保存先を利用できません。").Style(s.TextColor(s.Palette.TextMuted))
		return
	}
	if b.ngRevision == nil {
		b.ngRevision = ui.NewSignal(uint64(0))
	}
	entries := func() []commentAuthor { b.ngRevision.Get(); return b.commentNG.entries }

	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	ui.Show(func() bool { return len(entries()) == 0 }, func() {
		ui.Text("NGユーザーは登録されていません。").Style(s.TextColor(s.Palette.TextMuted))
	})
	ui.List(entries, func(author commentAuthor) commentAuthor { return author }, func(author commentAuthor, _ ui.ListRow) {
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
