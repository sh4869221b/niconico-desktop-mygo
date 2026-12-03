// Package mfgpuownership models the two-slot GPU-copy diagnostic. Its mutex
// protects tickets only. No device operation is performed with it held.
package mfgpuownership

import "sync"

const Slots = 2

type Ticket struct {
	Slot       int
	Generation uint64
	Serial     uint64
}

type Phase uint8

const (
	free Phase = iota
	writing
	ready
	reading
)

type slot struct {
	phase Phase
	id    Ticket
}

type Queue struct {
	mu sync.Mutex

	slots              [Slots]slot
	generation, serial uint64
	visible            Ticket
	closed, failed     bool
}

// BeginWrite never waits for a reader. A full queue drops a new incoming
// picture and preserves whatever the renderer has already completed.
func (q *Queue) BeginWrite() (Ticket, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.beginWrite(q.generation)
}

func (q *Queue) BeginWriteAt(generation uint64) (Ticket, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.beginWrite(generation)
}

func (q *Queue) beginWrite(generation uint64) (Ticket, bool) {
	if q.closed || q.failed || generation != q.generation {
		return Ticket{}, false
	}
	for i, s := range q.slots {
		if s.phase == free {
			q.serial++
			id := Ticket{i, q.generation, q.serial}
			q.slots[i] = slot{writing, id}
			return id, true
		}
	}
	return Ticket{}, false
}

// Written is called after producer-side GPU completion and any keyed
// source release. A stale completion drains its slot without publishing it.
func (q *Queue) Written(id Ticket) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	s := q.match(id, writing)
	if s == nil || q.failed {
		return false
	}
	if q.closed || id.Generation != q.generation || id.Serial <= q.visible.Serial {
		*s = slot{}
		return false
	}
	s.phase = ready
	return true
}

func (q *Queue) BeginRead() (Ticket, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed || q.failed {
		return Ticket{}, false
	}
	best := -1
	for i, s := range q.slots {
		if s.phase == reading {
			return Ticket{}, false // one renderer copy can be in flight
		}
		if s.phase != ready {
			continue
		}
		if s.id.Serial <= q.visible.Serial {
			q.slots[i] = slot{}
		} else if best < 0 || s.id.Serial > q.slots[best].id.Serial {
			best = i
		}
	}
	if best < 0 {
		return Ticket{}, false
	}
	for i, s := range q.slots {
		if s.phase == ready && i != best {
			q.slots[i] = slot{} // a completed, unclaimed write has no GPU reader
		}
	}
	q.slots[best].phase = reading
	return q.slots[best].id, true
}

// Read is called only after the renderer copy's event query completed. The
// renderer may switch its private view only when this method accepts it.
func (q *Queue) Read(id Ticket) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	s := q.match(id, reading)
	if s == nil || q.failed {
		return false
	}
	*s = slot{}
	if q.closed || id.Generation != q.generation {
		return false
	}
	q.visible = id
	return true
}

func (q *Queue) Visible() Ticket {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.visible
}

func (q *Queue) Generation() uint64 {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.generation
}

func (q *Queue) Failed() bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.failed
}

func (q *Queue) HasWork() bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, s := range q.slots {
		if s.phase == ready || s.phase == reading {
			return !q.closed && !q.failed
		}
	}
	return false
}

func (q *Queue) Seek() {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.invalidate()
}

func (q *Queue) Close() {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.closed = true
	q.invalidate()
}

// Fail quarantines this pool. The caller tears down the diagnostic device
// generation. It cannot reuse the pool after an uncertain native operation.
func (q *Queue) Fail() {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.failed = true
	q.invalidate()
}

func (q *Queue) Drained() bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return !q.failed && q.slots == [Slots]slot{}
}

func (q *Queue) invalidate() {
	q.generation++
	q.visible = Ticket{}
	for i, s := range q.slots {
		if s.phase == ready {
			q.slots[i] = slot{}
		}
	}
}

func (q *Queue) match(id Ticket, p Phase) *slot {
	if id.Slot < 0 || id.Slot >= len(q.slots) || id.Serial == 0 {
		return nil
	}
	s := &q.slots[id.Slot]
	if s.phase != p || s.id != id {
		return nil
	}
	return s
}

// Reader owns one private copy on the renderer thread. Beginning a copy is
// the only operation that can request its submission. An unproven query
// leaves the ticket and its shared source leased.
type Reader struct{ pending Ticket }

func (r *Reader) Pending() bool { return r.pending.Serial != 0 }

func (r *Reader) Begin(q *Queue) (Ticket, bool) {
	if r.Pending() {
		return Ticket{}, false
	}
	var ok bool
	r.pending, ok = q.BeginRead()
	return r.pending, ok
}

func (r *Reader) Complete(q *Queue) (Ticket, bool) {
	id := r.pending
	r.pending = Ticket{}
	return id, q.Read(id)
}
