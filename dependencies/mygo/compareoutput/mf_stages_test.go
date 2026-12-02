package compareoutput

import "testing"

func TestMFGenerationTracksCopyNotTextureSlot(t *testing.T) {
	m := newMFStages()
	first := m.Poll(1, 0, 1234, 10, false)
	m.Transfer(first, 7, "copied", 11, 0, 0, 0)
	m.Select(7, 101, 8, 12)
	if g := m.Reference(7, 101, 8, func() int64 { return 13 }); g != 1 {
		t.Fatalf("first generation %d", g)
	}
	if g := m.Reference(7, 101, 8, func() int64 { t.Fatal("repeat should not resample QPC"); return 0 }); g != 1 {
		t.Fatalf("redraw generation %d", g)
	}
	empty := m.Poll(1, 1, -1, 16, false)
	if empty.PTS != 0 || empty.Generation != 0 {
		t.Fatalf("S_FALSE carried a frame: %+v", empty)
	}
	second := m.Poll(1, 0, 5678, 20, false)
	m.Transfer(second, 7, "copied", 21, 0, 0, 0)
	m.Select(7, 101, 9, 22)
	if g := m.Reference(7, 101, 9, func() int64 { return 23 }); g != 2 {
		t.Fatalf("recycled slot kept generation %d", g)
	}
	if first.Generation != 1 || first.ReachedAt != 13 || second.Generation != 2 {
		t.Fatal("older ledger row was overwritten by a slot reuse")
	}
	m.Close(1, 30)
	if m.Closed != 30 || m.Reason != "" {
		t.Fatalf("closure: %d %s", m.Closed, m.Reason)
	}
}

func TestMFGenerationRejectsMismatchedImageAndEngine(t *testing.T) {
	m := newMFStages()
	row := m.Poll(1, 0, 0, 10, true)
	m.Transfer(row, 7, "copied", 11, 0, 0, 0)
	m.Select(7, 101, 8, 12)
	if g := m.Reference(7, 101, 7, func() int64 { return 13 }); g != 0 || m.Reason != "mf-renderer-image-unpaired" {
		t.Fatalf("old image matched recycled texture: %d %s", g, m.Reason)
	}
	m = newMFStages()
	m.Poll(1, 0, 0, 10, true)
	if m.Poll(2, 1, 0, 20, false) != nil || m.Reason != "mf-engine-changed" {
		t.Fatal("second engine was admitted")
	}
}

func TestMFTransferFailureCannotPublishGeneration(t *testing.T) {
	m := newMFStages()
	first := m.Poll(1, 0, 0, 10, false)
	m.Transfer(first, 7, "copy-unconfirmed", 11, 0, 0x887a0001, 0)
	if first.Generation != 0 || first.CopyHR != 0x887a0001 {
		t.Fatalf("unconfirmed transfer gained a generation: %+v", first)
	}
	second := m.Poll(1, 0, 0, 20, false)
	m.Transfer(first, 7, "copied", 21, 0, 0, 0)
	if second.Generation != 0 || m.Reason != "mf-transfer-unpaired" {
		t.Fatal("stale poll bound to a later transfer")
	}
}
