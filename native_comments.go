package main

import (
	"slices"
	"sort"
	"time"

	"github.com/sh4869221b/niconico-mygo-shared/density"
	"github.com/sh4869221b/niconico-mygo-shared/mygo/ui"
	"github.com/sh4869221b/niconico-mygo-shared/playback"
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
	n.heatmap = density.Histogram{}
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
			if j := n.allCues[i].Row; hidden[j/64]&(1<<(j%64)) != 0 {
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
	b.invalidateSettings()
	if b.win != nil {
		b.win.Invalidate()
	}
	if b.player != nil && b.player.win != nil {
		b.player.win.Invalidate()
	}
}

func (b *browser) drawNativeComments(c *ui.Context, n *nativePlayer, at time.Duration) {
	t := c.Theme()
	ui.Row(c).FillWidth().Wrap().Gap(5).AlignItems(ui.Center).Children(func() {
		label := "コメント一覧"
		switchLabel := "NG管理"
		if n.manageNG {
			label, switchLabel = "NGユーザー", "一覧に戻る"
		}
		ui.Text(c, label).Bold().Grow(1).MinWidth(0)
		if !n.manageNG {
			action := "追従を停止"
			if n.follow.manual {
				action = "再生位置に追従"
			}
			if ui.Button(c, action).Bind(&n.followButton).Clicked() {
				n.follow.manual = !n.follow.manual
				n.follow.positioned = false
				b.nativeDisplay.StopCommentFollow = n.follow.manual
				b.saveNativeDisplay()
			}
		}
		if ui.Button(c, switchLabel).Bind(&n.ngButton).Clicked() {
			n.manageNG = !n.manageNG
			n.follow.positioned = false
		}
	})
	if n.ngNotice != "" {
		ui.Text(c, n.ngNotice).TextColor(t.TextMuted).Role(ui.RoleStatus).Wrap()
	}
	if n.manageNG {
		b.drawCommentNG(c, n)
		return
	}
	if n.commentsFailed && ui.Button(c, "コメントを再取得").Disabled(n.commentsLoading).Clicked() {
		b.fetchNativeComments(b.player, n)
	}
	if len(n.commentRows) == 0 {
		msg := n.commentNotice
		if msg == "" {
			msg = "表示できるコメントはありません。"
		}
		ui.Text(c, msg).TextColor(t.TextMuted).Wrap()
		return
	}
	if n.commentNotice != "" {
		ui.Text(c, n.commentNotice).TextColor(t.TextMuted).Wrap()
	}
	if anchor := n.pendingCommentAnchor; anchor != nil {
		n.pendingCommentAnchor = nil
		if n.follow.manual {
			for i, index := range n.commentRows {
				row := n.allComments[index]
				if row.VposMs == anchor.position && row.Body == anchor.body && row.author == anchor.author {
					n.commentList.ScrollTo(i, ui.Start)
					break
				}
			}
		}
	}
	if n.commentList.Key == nil {
		n.commentList.Key = func(i int) any { return n.commentRows[i] }
	}
	n.commentList.Selected = &n.selectedComment
	follow := &n.follow
	force := !follow.positioned || at < follow.lastAt || at-follow.lastAt > 250*time.Millisecond
	follow.lastAt = at
	if force || c.Now().Sub(follow.lastScroll) >= 100*time.Millisecond {
		if row, move := follow.row(at, n.allComments, n.commentRows); move {
			first, last := n.commentList.Visible()
			if force || row < first || row > first+(last-first)*2/3 {
				n.commentList.ScrollTo(row, ui.Start)
				follow.lastScroll = c.Now()
			}
		}
	}
	group := int64(-1)
	if !follow.manual {
		group = reachedCommentGroup(at, n.allComments, n.commentRows)
	}
	ui.List(c, &n.commentList, len(n.commentRows), func(i int) {
		row := n.allComments[n.commentRows[i]]
		line := ui.Row(c).FillWidth().AlignItems(ui.Start).Padding(3, 4).Gap(6)
		// The list paints the selection behind this row's content.
		if i != n.selectedComment {
			if row.VposMs == group {
				line.Background(t.Selection)
			} else if i%2 == 0 {
				line.Background(t.Surface)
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
				c.Invalidate()
			}
		}).Children(func() {
			label, action := n.commentTime(row.VposMs)
			if row.VposMs == group {
				ui.Text(c, "▶").Label("現在のコメント")
			}
			if ui.Button(c.Key("comment-time"), label).Label(action).Tooltip("このコメントの時刻へ移動（一時停止は保持）").Disabled(n.stream == nil).Clicked() {
				n.seek(time.Duration(row.VposMs)*time.Millisecond, "comment")
			}
			ui.Text(c, row.Body).Grow(1).MinWidth(0).Wrap()
		})
	}).Grow(1).MinHeight(0).FillWidth().Focusable().Label("コメント一覧の行").ObserveInput(func(ev ui.InputEvent) {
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
		if ev.Kind == ui.InputScroll && ev.DY != 0 {
			n.follow.manual = true
		}
		return false
	})
	if n.focusCommentList && n.commentList.Focus(c) {
		n.focusCommentList = false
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
		item.label = playback.FormatTime(time.Duration(second) * time.Second)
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

func (b *browser) drawCommentNG(c *ui.Context, n *nativePlayer) {
	t := c.Theme()
	if b.commentNG.path == "" {
		ui.Text(c, "NG設定の保存先を利用できません。").TextColor(t.TextMuted).Wrap()
		return
	}
	entries := b.commentNG.entries
	if len(entries) == 0 {
		ui.Text(c, "NGユーザーは登録されていません。").TextColor(t.TextMuted).Wrap()
		return
	}
	ui.List(c, nil, len(entries), func(i int) {
		author := entries[i]
		label := "ユーザーID " + author.ID
		if author.Video != "" {
			label = "匿名 " + author.Video + " / " + author.ID[len(author.ID)-8:]
		}
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Column(c).Grow(1).MinWidth(0).Children(func() {
				ui.Text(c, label).Wrap()
				ui.Text(c, commentNGScope(author)).Wrap()
				meta := b.commentNG.metadata[author]
				if meta.Title != "" {
					ui.Text(c, "登録した動画: "+meta.Title).Wrap()
				}
				if !meta.AddedAt.IsZero() {
					ui.Text(c, "登録日: "+meta.AddedAt.Local().Format("2006-01-02")).Wrap()
				}
			})
			if ui.Button(c, "解除").Label("解除 " + label).Clicked() {
				b.submitCommentNGEdit(n, commentNGEdit{author, false})
				c.Invalidate()
			}
		})
	}).Grow(1).MinHeight(0).FillWidth()
}

func commentNGScope(a commentAuthor) string {
	if a.Video != "" {
		return "この動画だけで非表示にします。匿名投稿者を別の動画とは結び付けません。"
	}
	return "この公開ユーザーIDをすべての動画で非表示にします。"
}
