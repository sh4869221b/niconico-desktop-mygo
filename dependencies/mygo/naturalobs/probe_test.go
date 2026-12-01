package naturalobs

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestExclusiveBoundaries(t *testing.T) {
	var s session
	s.reset(1, 2, 10)
	s.cut(40)
	s.phase = Player
	s.cut(53)
	s.phase = Transfer
	s.cut(94)
	s.phase = Player
	s.cut(105)
	if s.wall[Outside] != 30 || s.wall[Player] != 24 || s.wall[Transfer] != 41 {
		t.Fatal(s.wall)
	}
	s.cut(104)
	if !s.invalid {
		t.Fatal("backward time accepted")
	}
}
func TestSelectionAndMeasurementModes(t *testing.T) {
	for _, mode := range []string{"off", "reference", "phases"} {
		t.Run(mode, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "capture.json")
			if err := legacyStart(mode, path); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = Stop() })
			BindPump()
			for _, outside := range []int64{0, 120000000, 245000000} {
				Media(1, 2, outside, true, true, true, true, false, false, true, true)
				if Watching(1) {
					t.Fatal("outside capture window")
				}
			}
			Media(1, 2, 140000000, false, true, true, true, false, false, true, true)
			if Watching(1) {
				t.Fatal("wrong video")
			}
			Media(1, 2, 140000000, true, true, true, true, false, false, true, true)
			Size(2, 640, 480)
			count := 0
			read := func() Stats { count++; return Stats{ID: 7} }
			host := HostFrame(1)
			outer := Begin(MF, InPlayer())
			inner := Begin(Transfer, InPlayer())
			inner.End()
			Poll(0, true, 13750000)
			outer.End()
			other := HostFrame(9)
			Poll(0, true, 999)
			other.End()
			d := Drawing(1, 21, 1044, 661)
			Submit(0, 3, 21, d, true, 0, read)
			Submit(1, 3, 21, d, true, 0, read)
			Submit(1, 3, 21, d, true, 258, read)
			Submit(1, 3, 22, d, true, 0, read)
			host.End()
			if mode == "off" {
				if count != 0 {
					t.Fatal("disabled query")
				}
				if _, err := os.Stat(path); !os.IsNotExist(err) {
					t.Fatal("disabled output")
				}
				return
			}
			if count != 1 {
				t.Fatal("unexpected native read count", count)
			}
			if len(live.rows) != 3 || !live.rows[0].Eligible || live.rows[1].Eligible || live.rows[2].Eligible {
				t.Fatal(live.rows)
			}
			if live.rows[0].Draw.Flags != 6 || live.rows[0].Draw.MediaUS != 140000000 {
				t.Fatal(live.rows[0].Draw)
			}
			if (live.rows[0].Counts[Published] == 1) != (mode == "phases") {
				t.Fatal(live.rows[0].Counts)
			}
			if mode == "phases" && live.rows[0].PTS != 13750000 {
				t.Fatal("nonplayer transfer leaked")
			}
			var accumulated int64
			for _, v := range live.rows[0].Phases {
				accumulated += v
			}
			if mode == "reference" && accumulated != 0 {
				t.Fatal("reference phases")
			}
			if mode == "phases" {
				var sum int64
				for i, a := range live.rows[1].Phases {
					sum += a - live.rows[0].Phases[i]
				}
				if sum != live.rows[1].At-live.rows[0].At {
					t.Fatal("nonexclusive partition")
				}
			}
			stale := Begin(Player, true)
			oldEpoch := live.epoch
			Break(2)
			Media(1, 2, 160000000, true, true, true, true, false, false, true, true)
			stale.End()
			if !Watching(1) || live.invalid || live.depth != 0 || live.epoch <= oldEpoch {
				t.Fatal("stale scope after seek")
			}
			Media(1, 2, 160000001, true, false, true, true, false, false, true, true)
			if Watching(1) {
				t.Fatal("unconfirmed position")
			}
			if err := Stop(); err != nil {
				t.Fatal(err)
			}
			raw, err := os.ReadFile(path)
			var meta struct {
				Mode           string
				Total, Dropped int
				Invalid        bool
			}
			if err != nil || json.Unmarshal(raw, &meta) != nil || meta.Mode != mode || meta.Total != 3 || meta.Dropped != 0 || meta.Invalid {
				t.Fatal(meta, err)
			}
		})
	}
}
func TestOverflowAndReentrantEpoch(t *testing.T) {
	if err := legacyStart("phases", filepath.Join(t.TempDir(), "record")); err != nil {
		t.Fatal(err)
	}
	defer Stop()
	Media(1, 9, 140000000, true, true, true, true, false, false, true, false)
	live.rows = make([]Sample, 0, 1)
	outer := HostFrame(1)
	t1 := Begin(Player, true)
	t2 := Begin(Comments, true)
	t2.End()
	t1.End()
	d := Drawing(1, 21, 10, 20)
	for range 2 {
		Submit(1, 8, 21, d, true, 0, func() Stats { return Stats{} })
	}
	if live.dropped != 1 || len(live.rows) != 1 || live.invalid {
		t.Fatal("overflow or scope tracking")
	}
	Media(1, 9, 140000010, true, true, true, true, false, false, true, true)
	outer.End()
	if live.depth != 0 || live.epoch != 2 || live.currentHost != 0 {
		t.Fatal("mixed epoch")
	}
}

func TestRecorderWire(t *testing.T) {
	// Advance the virtual origin only in this test. All records, partition
	// transitions, delayed IDs and the JSON file are produced by the real recorder.
	path := os.Getenv("MYGO_OBSERVER_TEST_WIRE")
	if path == "" {
		path = filepath.Join(t.TempDir(), "synthetic.json")
	}
	if err := legacyStart("phases", path); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := Stop(); err != nil {
			t.Fatal(err)
		}
	}()
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	BindPump()
	type prior struct {
		id, refresh uint32
		us          int64
		tag         GPUFrame
	}
	prepareArm(t);naturalProgress(live.natural.Current)
 naturalProof(live.natural.Current).LastMediaUS=136000000
 var past []prior
	var vb uint32
	var elapsed int64
	for i := 0; elapsed <= 106_000_000; i++ {
		wait := int64(33333)
		p := GetMessage
		if i == 80 || i == 120 {
			wait = 200000
			p = Transfer
		}
		elapsed += wait
		vb += uint32((wait + 8333) / 16667)
		Media(1, 2, 136000000+elapsed, true, true, true, true, false, true, true, true)
		Size(2,640,480)
 Protocol(2,136000000+elapsed,true,true,1)
 Geometry(2,[12]float32{8,138,706,471,47,138,628,471,0,0,706,471})
		host := HostFrame(1)
		phase := Begin(p, true)
		live.origin = live.origin.Add(-time.Duration(wait) * time.Microsecond)
		phase.End()
		Poll(0, true, elapsed*10)
		ActivityEvent(2,"panel",0);ActivityEvent(2,"highlight",int64(i));ActivityEvent(2,"color",0);ActivityEvent(2,"marker",0);ActivityEvent(2,"auto_scroll",0);ActivityEvent(2,"overlay",0);ActivityEvent(2,"labels",1);ActivityViewport(2,i,i+8,false)
 Count(Panel,true)
 Count(Scroll,true)
		Count(Overlay, true)
		Labels(3)
		frame := int64(i + 1)
		past = append(past, prior{uint32(frame), vb, elapsed, TagGPU(1, 3, frame)})
		d := Drawing(1, frame, 1044, 661)
		Submit(1, 3, frame, d, true, 0, func() Stats {
			st := Stats{ID: uint32(frame), Hz: 1000000}
			if i >= 2 {
				old := past[i-2]
				st.Shown, st.Refresh, st.SyncRefresh, st.QPC = old.id, old.refresh, old.refresh, old.us
			}
			return st
		})
		if i >= 2 {
			GPUResult(past[i-2].tag, 700, 1000000)
		}
		host.End()
	}
}

func TestNestedPhaseHooksDoNotAllocate(t *testing.T) {
	if err := legacyStart("phases", filepath.Join(t.TempDir(), "trace")); err != nil {
		t.Fatal(err)
	}
	defer Stop()
	Media(1, 2, 140000000, true, true, true, true, false, true, true, true)
	n := testing.AllocsPerRun(1000, func() {
		h := HostFrame(1)
		outer := Begin(Renderer, true)
		inner := Begin(ReadKey, true)
		inner.End()
		outer.End()
		Count(Row, true)
		Labels(1)
		h.End()
	})
	if n != 0 {
		t.Fatalf("phase hooks allocated %v times per iteration", n)
	}
}
