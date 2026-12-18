package main

import (
	"time"

	"github.com/sh4869221b/niconico-mygo-shared/mygo/ui"
)

// Video cards and playback routes both use a canonical watch URL without
// playback parameters. History already keeps only the latest entry per URL.
func (b *browser) lastViewedAt(key string) time.Time {
	for i := range b.data.History {
		if e := &b.data.History[i]; e.URL == key && e.Kind == "動画" {
			return e.LastViewedAt
		}
	}
	return time.Time{}
}

func drawPreviousView(c *ui.Context, at time.Time) {
	if !at.IsZero() {
		ui.Text(c, "前回視聴日時："+at.Local().Format("2006-01-02 15:04")).TextColor(c.Theme().TextMuted).FontSize(12).Wrap()
	}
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
			p.win.Invalidate()
		}
	}
}
