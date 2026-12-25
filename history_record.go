package main

import "time"

// recordVideo captures player state on the UI thread. The save worker checks
// the current recording preference on each attempt before editing history.
func (b *browser) recordVideo(p *playerWindow, raw, title string) bool {
	e, ok := makeEntry(raw, title)
	if p == nil || b.player != p || !ok || e.Kind != "動画" {
		return true
	}
	b.rememberPlayerPreviousView(p, e.URL)
	if p.historyTarget != "" {
		if saved, ok := makeEntry(p.historyTarget, title); ok && saved.URL == e.URL {
			e = saved
		} else {
			p.historyTarget = ""
		}
	}
	suppressHistory := p.historySuppressed[e.URL]
	newVisit := p.historyVisitURL != e.URL
	async := b.librarySaves != nil
	var visit *time.Time
	canRecord := b.canRecordHistory
	if async {
		visit = p.queuedHistoryVisit
		if newVisit || visit == nil {
			visit = new(time.Time)
		}
		path := b.historySettingsPath
		canRecord = func() bool { return canRecordAt(path) }
	}
	visitedAt := time.Now().UTC()
	recording := false
	var recordedAt time.Time
	edit := func(data *library) bool {
		recordedAt = time.Time{}
		pinUpdated := data.fillPinTitle(e)
		recording = !suppressHistory && canRecord()
		if !recording {
			return pinUpdated
		}
		var changed bool
		next := e
		next.LastViewedAt = visitedAt
		recordedAt, changed = data.recordVisit(next, !newVisit, visit)
		return changed || pinUpdated
	}
	if async {
		request := librarySaveRequest{edit: edit, committed: func() {
			if !recordedAt.IsZero() {
				*visit = recordedAt
			}
		}}
		accepted := b.submitLibrarySave(request)
		if accepted && !suppressHistory {
			if newVisit || p.queuedHistoryVisit == nil {
				p.lastHistoryWrite = time.Time{}
			}
			p.historyVisitURL, p.queuedHistoryVisit = e.URL, visit
		}
		return accepted
	}
	b.changeLibrary(edit)
	if recording {
		if newVisit || p.historyVisitAt.IsZero() {
			p.historyVisitAt, p.lastHistoryWrite = recordedAt, time.Time{}
		}
		p.historyVisitURL = e.URL
	}
	if b.win != nil {
		b.win.Invalidate()
	}
	return true
}
