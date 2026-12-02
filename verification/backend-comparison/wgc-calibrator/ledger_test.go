package main

import (
	"encoding/binary"
	"testing"
)

func testCrop(id int, tag uint16) ([]byte, int) {
	pixels := make([]uint32, width*height)
	paint(pixels, id, tag)
	stride := cropWidth*4 + 32
	out := make([]byte, stride*cropHeight)
	for y := range cropHeight {
		for x := range cropWidth {
			binary.LittleEndian.PutUint32(out[y*stride+x*4:], pixels[(y+cropY)*width+x+cropX])
		}
	}
	return out, stride
}

func TestBothMarkersRoundTripAndRejectOtherRun(t *testing.T) {
	for id := range markerCount {
		crop, stride := testCrop(id, 0x705f)
		var a acquisition
		a.classify(crop, stride, 0x705f)
		if a.Outcome != "decoded" || *a.ID != id || a.Independent == nil || *a.Independent != id {
			t.Fatalf("ID %d: %+v", id, a)
		}
		a = acquisition{}
		a.classify(crop, stride, 0x705e)
		if a.Outcome != "unreadable" || a.ID != nil || a.Independent != nil {
			t.Fatalf("foreign run decoded: %+v", a)
		}
	}
}

func TestAcquisitionIndependentRowAndBootstrap(t *testing.T) {
	crop, stride := testCrop(54, 33)
	primaryCell := markerRows[0]*stride + 16*4
	for i := range 3 {
		crop[primaryCell+i] = 100
	}
	var a acquisition
	a.classify(crop, stride, 33)
	if a.Outcome != "unreadable" || a.ID != nil || a.Independent == nil || *a.Independent != 54 {
		t.Fatalf("missing evidence from second row: %+v", a)
	}
	crop, stride = testCrop(bootstrap, 33)
	a = acquisition{}
	a.classify(crop, stride, 33)
	if a.Outcome != "no-content-marker" || a.ID != nil || a.Independent != nil {
		t.Fatalf("bootstrap falsely decoded: %+v", a)
	}
}

func syntheticLedger() report {
	r := report{
		Scope: map[string]bool{
			"own_synthetic_window_only": true, "same_run_window_and_fixture_verified": true,
			"planned_ids_verified": true, "producer_closed_no_record_loss": true,
			"capture_closed_and_drained_no_record_loss":             true,
			"stage_and_same_acquisition_marker_provenance_verified": true,
		},
		ProducerHz: 10_000_000, CaptureHz: 10_000_000,
	}
	for id := range markerCount {
		stamp := int64(1_000_000 + id*166_667)
		r.Plan = append(r.Plan, id)
		r.Producer = append(r.Producer, produced{
			ID: id, Generated: stamp, Submitted: stamp + 1, GPU: stamp + 8,
			Present: []attempt{{Enter: stamp + 2, Return: stamp + 6}},
		})
		r.Frames = append(r.Frames, acquisition{
			Seq: id + 1, RawTime: stamp + 4, Acquired: stamp + 10, Released: stamp + 20,
			Readback: stamp + 30, Decode: stamp + 40, Outcome: "decoded", ID: &id, Independent: &id,
		})
	}
	return r
}

func TestStrictNormalUnknownAfter89Of90(t *testing.T) {
	for _, tc := range []struct {
		name  string
		edit  func(*report)
		want  string
		count int
	}{
		{"all", func(*report) {}, "matched-self-window-normal-only", 90},
		{"present accepted but WGC ID 54 unseen", func(r *report) {
			r.Frames = append(r.Frames[:54], r.Frames[55:]...)
			for i := range r.Frames {
				r.Frames[i].Seq = i + 1
			}
		}, "unknown", 89},
		{"primary unreadable but independent row valid", func(r *report) {
			r.Frames[54].Outcome, r.Frames[54].ID = "unreadable", nil
		}, "unknown", 89},
		{"present occluded", func(r *report) { r.Producer[30].Present[0].HRESULT = 0x087a0001 }, "unknown", 90},
		{"unqualified shutdown", func(r *report) { r.Scope["capture_closed_and_drained_no_record_loss"] = false }, "unknown", 90},
		{"decode before original frame was returned", func(r *report) { r.Frames[10].Readback = r.Frames[10].Acquired }, "unknown", 90},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := syntheticLedger()
			tc.edit(&r)
			r.finishClock(r.ProducerHz, r.CaptureHz)
			r.judgeNormal()
			if r.Normal != tc.want || r.Observed != tc.count {
				t.Fatalf("normal=%s observed=%d", r.Normal, r.Observed)
			}
		})
	}
}

func TestTimeSpanConversionAndClockLimits(t *testing.T) {
	for _, tc := range []struct {
		name                string
		delta, qpf, finalHz int64
		valid               bool
	}{
		{"one ms ahead", -12_000, 12_000_000, 12_000_000, true},
		{"one tick beyond one ms ahead", -12_001, 12_000_000, 12_000_000, false},
		{"two seconds old", 24_000_000, 12_000_000, 12_000_000, true},
		{"one tick beyond two seconds old", 24_000_001, 12_000_000, 12_000_000, false},
		{"different final frequency", 0, 12_000_000, 10_000_000, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const raw = 40_000_000
			stamp := raw * tc.qpf / 10_000_000
			arrival := stamp + tc.delta
			r := report{
				ProducerHz: tc.qpf, CaptureHz: tc.qpf,
				Frames: []acquisition{{RawTime: raw, Acquired: arrival, Released: arrival + 1}},
			}
			r.finishClock(tc.qpf, tc.finalHz)
			if r.Clock.Gate != tc.valid || r.Frames[0].Frame != stamp {
				t.Fatalf("clock=%+v frame=%+v", r.Clock, r.Frames[0])
			}
		})
	}
}
