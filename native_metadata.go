package main

import (
	"context"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

func (n *nativePlayer) metadataState() *ui.Signal[uint64] {
	if n.metadataRevision == nil {
		n.metadataRevision = ui.NewSignal(uint64(0))
	}
	return n.metadataRevision
}

func (n *nativePlayer) metadataChanged() {
	if n.metadataRevision != nil {
		n.metadataRevision.Set(n.metadataRevision.Peek() + 1)
	}
}

func (n *nativePlayer) acceptCommentData(data *nativeCommentData, blocked map[commentAuthor]bool) {
	n.stagedComments = data
	if n.stream != nil {
		n.installComments(blocked)
	}
	n.metadataChanged()
}

func (b *browser) acceptsNativeMetadata(p *playerWindow, n *nativePlayer, tag bool, generation uint64) bool {
	if b.closed || p == nil || b.player != p || p.native != n || n.metadataCtx == nil || n.metadataCtx.Err() != nil || routeFor(p.target).link != n.metadataRoute.link {
		return false
	}
	if tag {
		return generation == n.tagGeneration
	}
	return generation == n.commentGeneration
}

func (b *browser) fetchNativeTags(p *playerWindow, n *nativePlayer) {
	if n.tagLoading || !b.acceptsNativeMetadata(p, n, true, n.tagGeneration) {
		return
	}
	n.tagGeneration++
	generation := n.tagGeneration
	n.tagLoading = true
	n.tagNotice = "タグを読み込んでいます…"
	n.metadataChanged()
	go func() {
		ctx, cancel := context.WithTimeout(n.metadataCtx, 25*time.Second)
		defer cancel()
		tags, publisher, err := playbackDetails(ctx, b.catalog, n.metadataRoute, n.metadataWatch)
		mygo.RunOnMain(func() {
			if !b.acceptsNativeMetadata(p, n, true, generation) {
				return
			}
			n.tagLoading, n.tagFailed = false, err != nil
			n.tags, n.publisher, n.tagNotice = tags, publisher, "タグはありません。"
			if err != nil {
				n.tagNotice = "タグを取得できませんでした。"
			}
			n.metadataChanged()
		})
	}()
}

// An attempt fetches comments once on demand. Further requests still come
// from the explicit retry control in the comment list.
func (b *browser) fetchVisibleNativeComments(p *playerWindow, n *nativePlayer) {
	if n.commentGeneration != 0 {
		return
	}
	show := n.showComments || !n.hideCommentPanel
	if n.displayPending {
		// The first draw resolves the system motion preference. Start early
		// only when the saved settings guarantee a visible surface.
		show = !b.nativeDisplay.HideComments || b.nativeDisplay.Danmaku == "show"
	}
	if show {
		b.fetchNativeComments(p, n)
	}
}

func (b *browser) fetchNativeComments(p *playerWindow, n *nativePlayer) {
	if n.commentsLoading || !b.acceptsNativeMetadata(p, n, false, n.commentGeneration) {
		return
	}
	n.cancelStartMetrics()
	n.commentGeneration++
	generation := n.commentGeneration
	n.commentsLoading = true
	n.commentNotice = "コメントを読み込んでいます…"
	n.metadataChanged()
	go func() {
		ctx, cancel := context.WithTimeout(n.metadataCtx, 25*time.Second)
		defer cancel()
		rows, err := nativeComments(ctx, n.metadataWatch)
		details := &nativeCommentData{rows: rows, cues: makeDanmakuCues(rows)}
		// The list only needs the text, time and resolved author from here on.
		for i := range rows {
			rows[i].Commands = nil
		}
		if err != nil {
			details.notice = "コメントを取得できませんでした。"
		} else if len(rows) == 0 {
			details.notice = "表示できる日本語コメントはありません。"
		} else if len(rows) == 15000 {
			details.notice = "取得したコメントのうち15,000件まで表示しています。"
		}
		b.onCatalogMain(func() {
			if !b.acceptsNativeMetadata(p, n, false, generation) {
				return
			}
			n.commentsLoading, n.commentsFailed = false, err != nil
			n.acceptCommentData(details, b.commentNG.blocked)
		})
	}()
}
