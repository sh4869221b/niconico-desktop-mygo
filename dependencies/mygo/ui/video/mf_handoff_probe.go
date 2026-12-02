//go:build mygo_mf_handoff_probe

package video

import (
	"sync"
	"time"
)

// mfHandoffProbe models the handoff after existing first-picture presentation.
// All native producer work belongs outside the mutex, to a single owner;
// this probe neither creates nor moves a Media Foundation object.
type mfHandoffProbe struct {
	mu             sync.Mutex
	active, closed bool
	generation     uint64
	next           uint64
	writing        mfHandoffTicket
	visible, ready mfHandoffFrame
	readers        [3]int
	unusable       [3]bool
}

type mfHandoffTicket struct {
	generation, serial uint64
	slot               int
}

type mfHandoffFrame struct {
	ticket mfHandoffTicket
	pts    time.Duration
}

func (m *mfHandoffProbe) start(presentedPTS time.Duration) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.active || m.closed {
		return false
	}
	m.active, m.generation, m.next = true, 1, 1
	m.visible = mfHandoffFrame{mfHandoffTicket{generation: 1, serial: 1}, presentedPTS}
	return true
}

// reserve coalesces demand by admitting one outstanding write and no queue.
// The ready and visible slots cannot be changed by the producer.
func (m *mfHandoffProbe) reserve() (mfHandoffTicket, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.active || m.closed || m.writing.serial != 0 {
		return mfHandoffTicket{}, false
	}
	for slot, readers := range m.readers {
		if readers != 0 || m.unusable[slot] || m.visible.ticket.serial != 0 && m.visible.ticket.slot == slot ||
			m.ready.ticket.serial != 0 && m.ready.ticket.slot == slot {
			continue
		}
		m.next++
		m.writing = mfHandoffTicket{generation: m.generation, serial: m.next, slot: slot}
		return m.writing, true
	}
	return mfHandoffTicket{}, false
}

// complete must follow successful production and release of the writer's
// resource. It drops late work across a seek, source change or close.
func (m *mfHandoffProbe) complete(ticket mfHandoffTicket, pts time.Duration, wrote, reusable bool) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if ticket.serial == 0 || ticket != m.writing {
		return false
	}
	m.writing = mfHandoffTicket{}
	if !reusable {
		m.unusable[ticket.slot] = true
	}
	if !wrote || !reusable || m.closed || ticket.generation != m.generation {
		return false
	}
	m.ready = mfHandoffFrame{ticket, pts}
	return true
}

func (m *mfHandoffProbe) borrow() (mfHandoffFrame, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.active || m.closed {
		return mfHandoffFrame{}, false
	}
	changed := m.ready.ticket.serial != 0
	if changed {
		m.visible, m.ready = m.ready, mfHandoffFrame{}
	}
	if m.visible.ticket.serial != 0 {
		m.readers[m.visible.ticket.slot]++
	}
	return m.visible, changed
}

// The consumer releases only after issuing the draws under the native keyed
// mutex. A D3D owner would also honor AcquireSync/ReleaseSync on that texture.
func (m *mfHandoffProbe) release(frame mfHandoffFrame) {
	if frame.ticket.serial == 0 {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.readers[frame.ticket.slot]--
}

func (m *mfHandoffProbe) reset() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.invalidate()
}

func (m *mfHandoffProbe) close() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.closed = true
	m.invalidate()
}

// The in-flight reservation and consumer leases remain owned until their
// work drains. No live slot is reclaimed by invalidation.
func (m *mfHandoffProbe) invalidate() {
	m.generation++
	m.visible, m.ready = mfHandoffFrame{}, mfHandoffFrame{}
}
