//go:build mygo_mf_threadtime

package d3d11

import (
	"encoding/json"
	"os"
	"syscall"
	"unsafe"

	"github.com/egoist/mygo/internal/scene"
)

var threadTimePath = os.Getenv("MYGO_MF_THREADTIME_REPORT")
var timingDLL = syscall.NewLazyDLL("kernel32.dll")
var timingQPC = timingDLL.NewProc("QueryPerformanceCounter")
var timingFrequency = timingDLL.NewProc("QueryPerformanceFrequency")
var timingThread = timingDLL.NewProc("GetCurrentThreadId")
var timingCPU = timingDLL.NewProc("GetThreadTimes")

// Use the same QPC clock as the native-output fixture, with no capture probe.
func timingCounter(proc *syscall.LazyProc) int64 {
	var n int64
	if ok, _, _ := proc.Call(uintptr(unsafe.Pointer(&n))); ok == 0 {
		return 0
	}
	return n
}

type threadSample struct {
	id                     uintptr
	creation, kernel, user uint64
	qpc, cost              int64
}

func sampleThread() threadSample {
	var s threadSample
	var exit uint64
	start := timingCounter(timingQPC)
	s.id, _, _ = timingThread.Call()
	ok, _, _ := timingCPU.Call(^uintptr(1), uintptr(unsafe.Pointer(&s.creation)), uintptr(unsafe.Pointer(&exit)), uintptr(unsafe.Pointer(&s.kernel)), uintptr(unsafe.Pointer(&s.user)))
	id, _, _ := timingThread.Call()
	s.qpc = timingCounter(timingQPC)
	if start <= 0 || s.qpc < start {
		return threadSample{}
	}
	if ok == 0 || id != s.id {
		s.id = 0 // Preserve the QPC gap, but withhold its CPU evidence.
	}
	s.cost = s.qpc - start
	return s
}

type cpuDelta struct {
	User100ns, Kernel100ns uint64
}

func threadDelta(a, b threadSample) *cpuDelta {
	if a.id == 0 || a.id != b.id || a.creation == 0 || a.creation != b.creation ||
		a.qpc <= 0 || b.qpc < a.qpc || b.kernel < a.kernel || b.user < a.user {
		return nil
	}
	return &cpuDelta{b.user - a.user, b.kernel - a.kernel}
}

type threadGap struct {
	PreviousReturnQPC, PresentEnterQPC, PresentReturnQPC int64
	GapCPU, PresentCPU                                   *cpuDelta
	NonSuccessAttempts                                   int
}

type nativeSizeEvidence struct {
	First, Last      [2]uint32
	Changed, Missing bool
}

func (d *nativeSizeEvidence) observe(size [2]uint32) {
	if size[0] == 0 || size[1] == 0 {
		d.Missing = true
		return
	}
	if d.First == [2]uint32{} {
		d.First = size
	}
	d.Changed = d.Changed || d.First != size
	d.Last = size
}

func (d nativeSizeEvidence) stable() *[2]uint32 {
	if d.Missing || d.Changed || d.First == [2]uint32{} {
		return nil
	}
	return &d.First
}

func (r *Renderer) threadTimeVideo(s *scene.Surface) {
	if threadTimePath != "" && !r.uncapped {
		r.threadTime.decoded.observe(s.MFNativeSize)
	}
}

type threadTiming struct {
	decoded        nativeSizeEvidence
	hz             int64
	previous       threadSample
	failed         int
	count, kept    int
	maxSampleTicks int64
	gaps           [32]threadGap
}

// The paced renderer is called on MyGo's existing UI thread. Uncapped
// rendering has a separate submission goroutine and is explicitly excluded.
func (r *Renderer) threadTimeStart() threadSample {
	if threadTimePath == "" || r.uncapped || len(r.video.shared) == 0 {
		return threadSample{}
	}
	if r.threadTime.hz == 0 {
		r.threadTime.hz = timingCounter(timingFrequency)
	}
	return sampleThread()
}

func (t *threadTiming) record(entry, end threadSample, success bool) {
	t.maxSampleTicks = max(t.maxSampleTicks, entry.cost, end.cost)
	if !success {
		t.failed++
		return
	}
	previous, failed := t.previous, t.failed
	t.previous, t.failed = end, 0
	if previous.qpc <= 0 || end.qpc < previous.qpc || t.hz <= 0 || end.qpc-previous.qpc < (t.hz+9)/10 {
		return
	}
	t.count++
	if t.kept == len(t.gaps) {
		return
	}
	row := threadGap{PreviousReturnQPC: previous.qpc, PresentEnterQPC: entry.qpc, PresentReturnQPC: end.qpc, NonSuccessAttempts: failed}
	if entry.qpc >= previous.qpc && threadDelta(previous, entry) != nil && threadDelta(entry, end) != nil {
		row.GapCPU, row.PresentCPU = threadDelta(previous, end), threadDelta(entry, end)
	}
	t.gaps[t.kept] = row
	t.kept++
}

func (r *Renderer) threadTimeEnd(entry threadSample, hr uintptr) {
	if threadTimePath != "" && !r.uncapped && r.threadTime.hz > 0 {
		r.threadTime.record(entry, sampleThread(), hr == 0)
	}
}

func (r *Renderer) threadTimeClose() {
	t := &r.threadTime
	if t.hz == 0 {
		return
	}
	f, err := os.OpenFile(threadTimePath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return
	}
	defer f.Close()
	_ = json.NewEncoder(f).Encode(struct {
		QPCHz, MaxSampleTicks int64
		Gaps, Omitted         int
		Rows                  []threadGap
		DecodedSize           *[2]uint32
		DecodedEvidence       nativeSizeEvidence
	}{t.hz, t.maxSampleTicks, t.count, t.count - t.kept, t.gaps[:t.kept], t.decoded.stable(), t.decoded})
}
