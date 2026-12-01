//go:build windows

package d3d11

import (
	"github.com/egoist/mygo/naturalobs"
	"sync"
	"unsafe"
)

type naturalStats struct {
	Count, Refresh, SyncRefresh, _ uint32
	QPC, GPU                       int64
}
type naturalQueryScratch struct {
	id    uint32
	stats naturalStats
	arg   [1]uintptr
}

var naturalFrequency = sync.OnceValue(func() int64 {
	var hz int64
	if ok, _, _ := kernel32.NewProc("QueryPerformanceFrequency").Call(uintptr(unsafe.Pointer(&hz))); ok == 0 {
		return 0
	}
	return hz
})

func (r *Renderer) SetNaturalHost(h int64) { r.naturalHost = h;naturalobs.DiagnosticBind(h) }
func (r *Renderer) naturalStats() naturalobs.Stats {
	q := &r.naturalScratch
	q.id, q.stats = 0, naturalStats{}
	q.arg[0] = uintptr(unsafe.Pointer(&q.id))
	a := call(r.swapChain, 17, q.arg[:]...)
	q.arg[0] = uintptr(unsafe.Pointer(&q.stats))
	b := call(r.swapChain, 16, q.arg[:]...)
	q.arg[0] = 0
	st := q.stats
	return naturalobs.Stats{IDHR: uint32(a), StatsHR: uint32(b), ID: q.id, Shown: st.Count, Refresh: st.Refresh, SyncRefresh: st.SyncRefresh, QPC: st.QPC, Hz: naturalFrequency()}
}
