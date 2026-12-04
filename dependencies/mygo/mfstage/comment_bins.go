//go:build mygo_mf_stage_diag

package mfstage

import "time"

const commentWindowMS = 10000
const commentWindowCount = 21

type commentWindowReport struct {
	StartMS        int             `json:"start_ms"`
	ThroughMS      int             `json:"through_ms_exclusive"`
	ViewFrames     int             `json:"comment_view_frames"`
	Admissions     int             `json:"comment_admissions"`
	ReplayFrames   int             `json:"replay_frames"`
	Foreground     int             `json:"foreground_measurements"`
	Prepared       int             `json:"premeasurements"`
	PeakForeground int             `json:"max_foreground_measurements_per_view"`
	Present        intervalSummary `json:"present_intervals"`
}
type commentWindow struct {
	counts    commentWindowReport
	intervals histogram
}
type commentWindows struct {
	firstConfirmedNS int64
	firstPresentNS   int64
	firstSet         bool
	firstMS          int64
	latest           sample
	previousPresent  int64
	previousBucket   int
	windows          [commentWindowCount]commentWindow
}

func (w *commentWindows) observe(p sample) {
	if !w.firstSet {
		w.firstSet, w.firstMS, w.firstConfirmedNS = true, p.MediaMS, p.NS
	}
	w.latest = p
}
func commentBucket(ms int64) int {
	if ms < 0 || ms >= commentWindowCount*commentWindowMS {
		return -1
	}
	return int(ms / commentWindowMS)
}
func (w *commentWindows) present(at int64) {
	if !w.firstSet || at < w.latest.NS || at <= w.previousPresent {
		return
	}
	if w.firstPresentNS == 0 {
		w.firstPresentNS = at
	}
	bucket := commentBucket(w.latest.MediaMS)
	if bucket >= 0 && w.previousPresent != 0 && w.previousBucket == bucket {
		w.windows[bucket].intervals.add(time.Duration(at - w.previousPresent))
	}
	w.previousBucket, w.previousPresent = bucket, at
}
func CommentFrame(ms int64, admissions, foreground int, replay bool) {
	r := Current()
	bucket := commentBucket(ms)
	if r == nil || r.comments == nil || bucket < 0 {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.ended || !r.comments.firstSet {
		return
	}
	c := &r.comments.windows[bucket].counts
	c.ViewFrames++
	if replay {
		c.ReplayFrames++
	} else {
		c.Admissions += admissions
	}
	c.Foreground += foreground
	c.PeakForeground = max(c.PeakForeground, foreground)
}
func CommentPrepared(ms int64, n int) {
	r := Current()
	bucket := commentBucket(ms)
	if r == nil || r.comments == nil || bucket < 0 || n == 0 {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.ended && r.comments.firstSet {
		r.comments.windows[bucket].counts.Prepared += n
	}
}
func (w *commentWindows) report() []commentWindowReport {
	result := make([]commentWindowReport, len(w.windows))
	for i, item := range &w.windows {
		row := item.counts
		row.StartMS, row.ThroughMS = i*commentWindowMS, (i+1)*commentWindowMS
		row.Present = item.intervals.timing()
		result[i] = row
	}
	return result
}
