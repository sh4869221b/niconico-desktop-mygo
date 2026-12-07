package main

import (
	"slices"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Video cards and playback routes both use a canonical watch URL without
// playback parameters. History already keeps only the latest entry per URL.
func (b *browser) lastViewedAt(key string) time.Time {
	i := slices.IndexFunc(b.data.History, func(e entry) bool { return e.URL == key && e.Kind == "動画" })
	if i >= 0 {
		return b.data.History[i].LastViewedAt
	}
	return time.Time{}
}

func drawPreviousView(at time.Time) {
	if !at.IsZero() {
		ui.Text("前回視聴日時："+at.Local().Format("2006-01-02 15:04")).Style(s.TextColor(s.Palette.TextMuted), s.FontSize(12))
	}
}

func (b *browser) drawCatalogPreviousView(key string) {
	if b.libraryListRevision == nil {
		b.libraryListRevision = ui.NewSignal(uint64(0))
	}
	ui.DynamicOn(func() time.Time { b.libraryListRevision.Get(); return b.lastViewedAt(key) }, drawPreviousView)
}

// Snapshot before recording this visit. A zero value is also a snapshot, so
// resolving a title later cannot make a first visit look like a repeat visit.
func (b *browser) rememberPlayerPreviousView(p *playerWindow, key string) {
	if key == "" || p.previousViewKey == key {
		return
	}
	p.previousViewVisit++
	p.previousViewKey, p.previousViewAt = key, b.lastViewedAt(key)
}

// Deleting the history entry must remove its timestamp from an open player,
// not just from the list. This runs on library changes, not on video frames.
func (b *browser) forgetRemovedPlayerPreviousView() {
	p := b.player
	if p != nil && !p.previousViewAt.IsZero() && b.lastViewedAt(p.previousViewKey).IsZero() {
		p.previousViewAt = time.Time{}
		if p.win != nil {
			p.invalidateWebPlayer()
			p.refreshNativeView()
		}
	}
}
