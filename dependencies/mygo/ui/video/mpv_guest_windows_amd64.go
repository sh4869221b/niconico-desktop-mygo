//go:build mygo_experiment_mpv

package video

import (
	"errors"
	"github.com/egoist/mygo/ui"
	"math"
	"net/url"
	"strconv"
	"strings"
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

type guestMPV struct {
	GuestLedger
	origin time.Time
}

func (g *guestMPV) now() int64 { return time.Since(g.origin).Milliseconds() }

// Only the opaque, loopback URL returned by the app relay is accepted.
// This entry never uses the synthetic readback/marker probes.
func OpenD3D11GuestEvidence(local, dll string, origin time.Time) (*MPVFixturePlayback, func() GuestEvidence, error) {
	u, err := url.Parse(local)
	if err != nil || u.Scheme != "http" || u.Hostname() != "127.0.0.1" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.RawPath != "" || len(u.Path) > 16000 || origin.IsZero() {
		return nil, nil, errors.New("invalid local relay")
	}
	port, err := strconv.ParseUint(u.Port(), 10, 16)
	path, ok := strings.CutPrefix(u.Path, "/")
	token, leaf, split := strings.Cut(path, "/")
	name, ext := strings.CutSuffix(leaf, ".m3u8")
	const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789_-"
	if err != nil || port == 0 || !ok || !split || len(token) != 43 || !ext || name == "" || strings.Trim(token, alphabet) != "" || strings.Trim(name, alphabet) != "" {
		return nil, nil, errors.New("invalid local relay")
	}
	g := &guestMPV{origin: origin}
	e, err := newMPVEngine(local, dll, "d3d11va", false, g)
	if err != nil {
		return nil, nil, err
	}
	snapshot := func() GuestEvidence { e.mu.Lock(); defer e.mu.Unlock(); s := g.Data; s.Now.WallMS = g.now(); return s }
	return &MPVFixturePlayback{ui.NewEngineVideoPlayer(e), e.diagnostics, e.terminalSnapshot, e.done}, snapshot, nil
}

// Windows x64 passes the 16-byte mpv_render_param value by reference.
// target_time is a display scheduling deadline, never a media/sample PTS.
func (e *mpvEngine) guestFrameOffer() (uint64, bool) {
	if e.api.renderInfo == 0 {
		return 0, false
	}
	var info struct {
		flags  uint64
		target int64
	}
	param := mpvRenderParam{11, unsafe.Pointer(&info)}
	status := int32(mpvCall(e.api.renderInfo, e.render, uintptr(unsafe.Pointer(&param))))
	return info.flags, status == 0
}
func (e *mpvEngine) requestGuestCache(handle uintptr) {
	e.mu.Lock()
	g := e.guest
	if g == nil || e.closed || e.eof || g.Data.ReaderPending {
		e.mu.Unlock()
		return
	}
	g.Data.ReaderPending = true
	g.Data.ReaderQueries++
	e.mu.Unlock()
	key, _ := syscall.BytePtrFromString("demuxer-cache-state")
	if int32(mpvCall(e.api.getPropertyAsync, handle, mpvCacheReplyCookie, uintptr(unsafe.Pointer(key)), mpvFormatNode)) < 0 {
		e.mu.Lock()
		g.Data.ReaderPending = false
		g.missingCache(g.now())
		e.mu.Unlock()
	}
}
func (g *guestMPV) missingCache(now int64) {
	g.Data.ReaderUnavailable++
	for which := GuestAudioReader; which <= GuestVideoEnd; which++ {
		g.Clock(which, now, 0, false)
	}
}
func (e *mpvEngine) readGuestCache(ev *mpvEvent) {
	g := e.guest
	if g == nil || ev.userdata != mpvCacheReplyCookie {
		return
	}
	g.Data.ReaderPending = false
	now := g.now()
	p := (*mpvEventProperty)(ev.data)
	if ev.status < 0 || p == nil || p.format != mpvFormatNode || p.data == nil {
		g.missingCache(now)
		return
	}
	node := (*mpvNode)(p.data)
	eof := node.get("eof").flag()
	if eof == nil {
		g.missingCache(now)
		return
	}
	g.Data.ReaderReplies++
	g.Data.CacheForwardBytes = node.get("fw-bytes").bytes()
	var clocks [4]*int64
	_, streams := node.get("ts-per-stream").list(mpvFormatNodeArray)
	for i := range streams {
		entry := &streams[i]
		kind := entry.get("type")
		if kind == nil || kind.kind != mpvFormatString || kind.value == 0 {
			continue
		}
		k := 0
		switch mpvString((*byte)(cptr(uintptr(kind.value)))) {
		case "video":
			k = 1
		case "audio":
		default:
			continue
		}
		clocks[k], clocks[k+2] = entry.get("reader-pts").millis(), entry.get("cache-end").millis()
	}
	for k, val := range clocks {
		if val == nil {
			g.Clock(GuestAudioReader+k, now, 0, false)
		} else {
			g.Clock(GuestAudioReader+k, now, *val, true)
		}
	}
	if *eof && !g.Data.FirstReaderEOF.Known {
		g.First(&g.Data.FirstReaderEOF, now)
		m := g.Data.Now
		g.Data.AtReaderEOF = &m
		g.Data.CacheBytesAtFirstReaderEOF = g.Data.CacheForwardBytes
	}
}
