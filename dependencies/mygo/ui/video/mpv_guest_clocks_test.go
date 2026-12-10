//go:build mygo_experiment_mpv

package video

import (
	"encoding/json"
	"testing"
)

func TestGuestDeliveredClocksAndOutput(t *testing.T) {
	var l GuestLedger
	l.Clock(GuestAudio, 4, 4500, true)
	l.Write(5, 1, true, "native-d3d11va")
	l.Handoff(6)
	l.Clock(GuestCursor, 15, 5900, true)
	l.Clock(GuestCursor, 18, 20, true)
	step := l.Data.Ranges[GuestCursor].FirstOver250
	if step == nil || step.BackMS != 5880 || step.Before.WallMS != 15 || step.After.WallMS != 18 ||
		step.Before.Clocks[GuestAudio].WallMS != 4 || step.After.Output.FreshHandoffs != 1 || step.NextFreshHandoff != nil {
		t.Fatal("unmatched observation times")
	}
	for _, f := range []uint64{0, 3, 5, 32} {
		l.Write(20, f, true, "unknown")
		l.Handoff(21)
	}
	if l.Data.Ranges[GuestCursor].FirstOver250.NextFreshHandoff != nil {
		t.Fatal("redraw or repeat claimed as new picture")
	}
	l.Write(23, 9, true, "native-d3d11va")
	l.Handoff(24)
	next := l.Data.Ranges[GuestCursor].FirstOver250.NextFreshHandoff
	if next == nil || next.WallMS != 24 || next.Output.FreshHandoffs != 2 || step.NextFreshHandoff != nil {
		t.Fatal("missing fresh handoff or previously returned evidence mutated")
	}
	l.Clock(GuestCursor, 29, 5000, true)
	l.Clock(GuestCursor, 30, 0, false)
	l.Clock(GuestCursor, 32, -40, true)
	l.Clock(GuestCursor, 40, -41, true)
	r := l.Data.Ranges[GuestCursor]
	if r.Backwards != 2 || r.BackOver250MS != 1 || r.Missing != 1 || r.MinMS != -41 || r.MaxMS != 5900 || r.LastBack.BackMS != 1 {
		t.Fatal("missing sample bridged, signed clock clamped, or small step lost")
	}
	if l.Data.EndEvents != 0 || l.Data.EndReason != nil || l.Data.FirstEOF.Known {
		t.Fatal("manufactured terminal event")
	}
}

func TestGuestBoundedManySteps(t *testing.T) {
	var l GuestLedger
	for i := int64(0); i < 2000; i++ {
		l.Clock(GuestVideoEnd, i*2, 600000+i, true)
		l.Clock(GuestVideoEnd, i*2+1, i, true)
		l.Write(i*2+1, 1, true, "software")
		l.Handoff(i*2 + 1)
	}
	r := l.Data.Ranges[GuestVideoEnd]
	data, err := json.Marshal(l.Data)
	if err != nil || len(data) > 100000 || r.Backwards != 2000 || r.LastBack.After.WallMS != 3999 || r.FirstBack.After.WallMS != 1 ||
		l.Data.Now.Output.SoftwareOrCopyWrites != 2000 || l.Data.Now.Output.NativeWrites != 0 {
		t.Fatal("unbounded, lost ranges, or software qualified")
	}
	l.Clock(GuestCursor, 4010, 636079, true)
	if l.Data.CursorMilestones[4] == nil || l.Data.CursorMilestones[5] != nil || l.Data.CursorMilestones[4].Clocks[GuestVideoEnd].WallMS != 3999 {
		t.Fatal("unobserved milestone reported")
	}
}
