//go:build mygo_experiment_mpv

package video

import (
	"math"
	"syscall"
	"time"
	"unsafe"
)

const (
	mpvFormatNode      = 6
	mpvFormatNodeArray = 7
	mpvFormatNodeMap   = 8

	mpvEventGetPropertyReply = 3
	mpvCacheReplyCookie      = 0x43414348
)

// MPV node pointers are owned by the reply event until the next wait_event.
// The observer copies a finite list of scalar fields while handling the reply.
type mpvNode struct {
	value uint64
	kind  int32
}

type mpvNodeList struct {
	num    int32
	values *mpvNode
	keys   **byte
}

func (n *mpvNode) list(kind int32) (*mpvNodeList, []mpvNode) {
	if n == nil || n.kind != kind || n.value == 0 {
		return nil, nil
	}
	list := (*mpvNodeList)(cptr(uintptr(n.value)))
	if list.num <= 0 || list.num > 64 || list.values == nil {
		return nil, nil
	}
	return list, unsafe.Slice(list.values, list.num)
}

func (n *mpvNode) get(key string) *mpvNode {
	list, values := n.list(mpvFormatNodeMap)
	if list == nil || list.keys == nil {
		return nil
	}
	for i, k := range unsafe.Slice(list.keys, list.num) {
		if mpvString(k) == key {
			return &values[i]
		}
	}
	return nil
}

func (n *mpvNode) millis() *int64 {
	if n == nil || n.kind != mpvFormatDouble {
		return nil
	}
	return mpvTimelineMillis(math.Float64frombits(n.value))
}

func mpvTimelineMillis(seconds float64) *int64 {
	if math.Abs(seconds) > 1e9 || math.IsNaN(seconds) {
		return nil
	}
	return new(int64(math.Round(seconds * 1000)))
}

func (n *mpvNode) flag() *bool {
	if n == nil || n.kind != mpvFormatFlag {
		return nil
	}
	return new(int32(n.value) != 0)
}

func (n *mpvNode) bytes() *int64 {
	if n == nil || n.kind != mpvFormatInt64 || int64(n.value) < 0 {
		return nil
	}
	return new(int64(n.value))
}

func mpvCacheSampleFrom(node *mpvNode, now int64) *MPVCacheSample {
	eof := node.get("eof").flag()
	if eof == nil {
		return nil
	}
	s := &MPVCacheSample{ObservedNS: now, ReaderEOF: *eof, EOFCached: node.get("eof-cached").flag(),
		ForwardBytes: node.get("fw-bytes").bytes()}
	_, streams := node.get("ts-per-stream").list(mpvFormatNodeArray)
	for i := range streams {
		entry := &streams[i]
		kind := entry.get("type")
		if kind == nil || kind.kind != mpvFormatString || kind.value == 0 {
			continue
		}
		t := MPVCacheTrack{ReaderMS: entry.get("reader-pts").millis(), EndMS: entry.get("cache-end").millis()}
		switch mpvString((*byte)(cptr(uintptr(kind.value)))) {
		case "audio":
			s.Audio = &t
		case "video":
			s.Video = &t
		}
	}
	return s
}

func (e *mpvEngine) requestCache(handle uintptr) {
	e.mu.Lock()
	state := e.terminal.Cache
	if e.closed || e.eof || state.Pending || e.api.getPropertyAsync == 0 {
		e.mu.Unlock()
		return
	}
	state.Pending = true
	state.Requests++
	e.cacheRequestNS = time.Since(e.terminalOrigin).Nanoseconds()
	e.mu.Unlock()
	key, _ := syscall.BytePtrFromString("demuxer-cache-state")
	if status := int32(mpvCall(e.api.getPropertyAsync, handle, mpvCacheReplyCookie,
		uintptr(unsafe.Pointer(key)), mpvFormatNode)); status < 0 {
		e.mu.Lock()
		state.Pending = false
		state.Unavailable++
		e.mu.Unlock()
	}
}

func (e *mpvEngine) cacheReply(ev *mpvEvent) {
	if e.terminal == nil || e.terminal.Cache == nil || ev.cookie != mpvCacheReplyCookie {
		return
	}
	state := e.terminal.Cache
	state.Pending = false
	now := time.Since(e.terminalOrigin).Nanoseconds()
	state.MaxReplyNS = max(state.MaxReplyNS, now-e.cacheRequestNS)
	p := (*mpvEventProperty)(ev.data)
	if ev.status < 0 || p == nil || p.format != mpvFormatNode || p.data == nil {
		state.Unavailable++
		return
	}
	s := mpvCacheSampleFrom((*mpvNode)(p.data), now)
	if s == nil {
		state.Unavailable++
		return
	}
	if e.positionKnown {
		s.AppCursorMS = new(e.stats.Position.Milliseconds())
	}
	state.record(s)
}
