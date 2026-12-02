//go:build mygo_compare_output

// Package compareoutput records synthetic fixture output on the UI thread.
package compareoutput

import (
	"errors"
	"slices"
	"syscall"
	"unsafe"
)

const Width, Height = 1920, 1080
const MarkerWidth = Width / 2
const limit = 8192

type Row struct {
	Seq       int    `json:"seq"`
	Ref       int    `json:"video_ref"`
	Marker    *int   `json:"marker,omitempty"`
	MarkerPTS *int64 `json:"marker_source_pts_ns,omitempty"`
	Draw      int64  `json:"draw_qpc"`
	Enter     int64  `json:"present_enter_qpc"`
	Return    int64  `json:"present_return_qpc"`
	HRESULT   uint32 `json:"hresult"`
	Attempts  int    `json:"attempts"`
}

type Trace struct {
	Schema     string     `json:"schema"`
	Backend    string     `json:"backend"`
	MediaSHA   string     `json:"fixture_receipt_sha256"`
	ExeSHA     string     `json:"exe_sha256"`
	DrawSize   [2]int     `json:"draw_size_px"`
	VideoRect  [4]float32 `json:"video_rect_px"`
	Hz         int64      `json:"qpc_hz"`
	EndHz      int64      `json:"end_qpc_hz"`
	PairTicks  int64      `json:"qpc_pair_ticks_median"`
	ProbeTicks int64      `json:"readback_probe_ticks"`
	Probes     int        `json:"readback_probes"`
	Bound      bool       `json:"renderer_bound"`
	Closed     bool       `json:"renderer_closed"`
	Reason     string     `json:"failure,omitempty"`
	Rows       []Row      `json:"rows"`
}

var active *Trace

var qpc = syscall.NewLazyDLL("kernel32.dll").NewProc("QueryPerformanceCounter")
var qpf = syscall.NewLazyDLL("kernel32.dll").NewProc("QueryPerformanceFrequency")

func query(p *syscall.LazyProc) int64 {
	var value int64
	ok, _, _ := p.Call(uintptr(unsafe.Pointer(&value)))
	if ok == 0 {
		return 0
	}
	return value
}

func Start(backend, mediaSHA, exeSHA string) error {
	if active != nil {
		return errors.New("output trace already active")
	}
	hz := query(qpf)
	if hz <= 0 {
		return errors.New("QPC frequency unavailable")
	}
	var pairs [31]int64
	for i := range pairs {
		a, b := Tick(), Tick()
		if a <= 0 || b < a {
			return errors.New("QPC read failed")
		}
		pairs[i] = b - a
	}
	slices.Sort(pairs[:])
	active = &Trace{Schema: "mygo-app-output-qpc-v1", Backend: backend, MediaSHA: mediaSHA, ExeSHA: exeSHA,
		Hz: hz, PairTicks: pairs[len(pairs)/2], Rows: make([]Row, 0, limit)}
	return nil
}

func Tick() int64    { return query(qpc) }
func Active() *Trace { return active }

func Finish() *Trace {
	t := active
	active = nil
	if t != nil {
		t.EndHz = query(qpf)
	}
	return t
}

func (t *Trace) Fail(reason string) {
	if t.Reason == "" {
		t.Reason = reason
	}
}

func (t *Trace) Append(ref int) *Row {
	if len(t.Rows) == cap(t.Rows) {
		t.Fail("ledger-full")
		return nil
	}
	seq := len(t.Rows) + 1
	if ref < 0 { // This submission's marker will be identified by its own copy.
		ref = seq
	}
	t.Rows = append(t.Rows, Row{Seq: seq, Ref: ref, Draw: Tick()})
	return &t.Rows[seq-1]
}

func (t *Trace) Charge(start int64) {
	end := Tick()
	if start <= 0 || end < start {
		t.Fail("invalid-probe-clock")
		return
	}
	t.ProbeTicks += end - start
	t.Probes++
}
