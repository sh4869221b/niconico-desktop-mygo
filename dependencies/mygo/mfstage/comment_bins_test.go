//go:build mygo_mf_stage_diag

package mfstage

import (
	"testing"
	"time"
)

func TestCommentWindowsKeepOpeningSeparate(t *testing.T) {
	r := StartCommentComparison(1)
	t.Cleanup(func() { r.Stop() })
	ms := int64(time.Millisecond)
	r.comments.present(1 * ms)
	r.comments.present(2 * ms)
	r.observe(3*ms, 0, true, false, Geometry{})
	r.record(row{Present, 4 * ms, 5 * ms, 0})
	r.record(row{Present, 6 * ms, 7 * ms, 1})
	r.record(row{Present, 8 * ms, 105 * ms, 0})
	CommentFrame(0, 8, 4, false)
	CommentFrame(100, 5, 2, true)
	CommentPrepared(100, 3)
	CommentFrame(10000, 12, 7, false)
	CommentPrepared(210000, 10)
	r.observe(110*ms, 10*time.Second, true, false, Geometry{})
	r.record(row{Present, 111 * ms, 112 * ms, 0})
	r.record(row{Present, 113 * ms, 114 * ms, 0})
	out := r.Stop()
	open, dense := out.CommentWindows[0], out.CommentWindows[1]
	if open.Admissions != 8 || open.Foreground != 6 || open.Prepared != 3 || open.ReplayFrames != 1 ||
		open.Present.Samples != 1 || open.Present.AtLeast100MS != 1 || dense.Present.Samples != 1 || dense.Admissions != 12 {
		t.Fatalf("wrong window attribution: %+v / %+v", open, dense)
	}
	if out.PresentIntervals.Samples != 0 || len(out.CommentWindows) != 21 {
		t.Fatal("comparison changed existing warm aggregate")
	}
}
