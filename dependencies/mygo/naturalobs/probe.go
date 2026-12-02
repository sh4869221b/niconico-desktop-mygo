// Built only into the isolated observation executable. All hooks run on the
// existing UI thread. Media Foundation callbacks and background waits never write.
package naturalobs

import (
	"encoding/json"
	"errors"
	"os"
	"time"
)

type Phase int

const (
	Outside Phase = iota
	GetMessage
	Dispatch
	Player
	OtherWindow
	Ready
	MF
	Tick
	WriteKey
	Transfer
	WriteRelease
	Renderer
	Build
	Issue
	ReadKey
	ReadRelease
	Present
	Comments
	RowBuild
	Danmaku
	Query
	phaseCount
)

var names = [phaseCount]string{"outside", "get_message", "dispatch", "player", "other_window", "ready", "mf_other", "mf_tick", "mf_write_key", "mf_transfer", "mf_write_release", "renderer_other", "render_build", "render_issue", "gpu_read_key", "gpu_read_release", "present", "comment_panel", "comment_rows", "danmaku", "observer"}

type Event int

const (
	FrameCall Event = iota
	FreshTick
	Published
	WriterFailed
	TransferFailed
	ReaderFailed
	Scroll
	Panel
	Row
	Overlay
	HostArrival
	OverlayLabels
	eventCount
)

var counters = [eventCount]string{"frame_calls", "fresh_ticks", "published", "write_key_failed", "transfer_failed", "read_key_failed", "comment_scroll", "panel_calls", "row_builds", "overlay_calls", "host_arrivals", "overlay_labels_built"}

type Draw struct {
 AcquisitionSeq int64
 Comparison Comparison
 Activity Activity
	TransferPTS, Published, OverlayPasses, OverlayLabels int64
	Host, Source, Epoch, Frame                           int64
	At, ClockAt, MediaUS                                 int64
	Flags, VideoW, VideoH, W, H                          int
}

type Stats struct {
	IDHR, StatsHR, ID, Shown, Refresh, SyncRefresh uint32
	QPC, Hz                                        int64
}
type GPUFrame struct{ Epoch, Host, Chain, Frame int64 }
type GPURead struct {
	GPUFrame
	Ticks, Frequency uint64
	ReturnedAt       int64
}
type Sample struct {
 AcquisitionSeq int64
	Seq, Epoch, Host, Chain, Frame, At, AfterCPU, AfterQuery int64
	Kernel, User                                             int64 // Windows 100 ns counts; -1 means unavailable
	Eligible                                                 bool
	PumpThread                                               bool
	PresentHR                                                uint32
	Draw                                                     Draw
	Stats                                                    Stats
	Phases                                                   [phaseCount]int64 // cumulative exclusive monotonic nanoseconds within epoch
	Counts                                                   [eventCount]int64
	PTS                                                      int64 // last successful stock transfer, 100 ns; physical output is unmeasured
}
type session struct {
 joint *jointRecorder
 acquisition *acquisitionState
 natural naturalState
 diagnostic readinessState
 comparison Comparison
 activity Activity
	file                                 *os.File
	origin                               time.Time
	mode                                 string
	rows                                 []Sample
	gpu                                  []GPURead
	gpuDropped                           int
	dropped                              int
	invalid                              bool
	thread                               uint32
	id, host, source, epoch, currentHost int64
	active                               bool
	last, age, media, pts                int64
	flags, vw, vh                        int
	phase                                Phase
	depth                                int
	wall                                 [phaseCount]int64
	counts                               [eventCount]int64
}

var live *session

func Start(mode, path string) error {
	if mode == "" || mode == "off" {
		return nil
	}
	if live != nil || (mode != "reference" && mode != "phases") {
		return errors.New("invalid observation mode")
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	live = &session{file: file, origin: time.Now(), mode: mode, rows: make([]Sample, 0, 16384)}
	if err:=configureAcquisition(live);err!=nil{_ = file.Close();live=nil;return err}
 if err:=configureJoint(live);err!=nil{_ = file.Close();live=nil;return err}
 if err:=configureReadiness(live);err!=nil{_ = file.Close();live=nil;return err}
 if mode == "phases" {
		live.gpu = make([]GPURead, 0, 16384)
	}
	return nil
}
func Stop() error {
	s := live
	if s == nil {
		return nil
	}
	s.diagnostic.heartbeat(s,true)
 live = nil
	doc := struct {
		Format         int
		Mode           string
		Phases         [phaseCount]string
		Counters       [eventCount]string
		Total, Dropped int
		Invalid        bool
		Rows           []Sample
		GPU            []GPURead
		GPUDropped     int
 Acquisition AcquisitionReport
 Joint *JointReport
 Purpose string
 Readiness Readiness
	}{1, s.mode, names, counters, len(s.rows) + s.dropped, s.dropped, s.invalid, s.rows, s.gpu, s.gpuDropped,acquisitionSnapshot(s),jointFinish(s),s.diagnostic.Purpose,s.diagnostic.Readiness}
	err := json.NewEncoder(s.file).Encode(&doc)
	closeErr := s.file.Close()
	if err != nil {
		return err
	}
	return closeErr
}
func Enabled() bool { return live != nil }
func BindPump() {
	if live != nil {
		live.thread = currentID()
 bridgeBind(live)
	}
}
func NewID() int64 {
	if live == nil {
		return 0
	}
	live.id++
	return live.id
}
func (s *session) now() int64 { return time.Since(s.origin).Nanoseconds() }
func (s *session) cut(at int64) {
	if at < s.last {
		s.invalid = true
		return
	}
	s.wall[s.phase] += at - s.last
	s.last = at
}
func (s *session) reset(host, source, at int64) {
	s.host, s.source, s.currentHost = host, source, 0
	s.active = true
	s.epoch++
	s.last = at
	s.pts = -1
	s.vw, s.vh = 0, 0
	s.depth, s.phase = 0, Outside
	s.wall = [phaseCount]int64{}
	s.counts = [eventCount]int64{}
}
func Break(source int64) {
	if live != nil && live.source == source {
		live.active = false
	}
}
func Media(host, source, positionUS int64, target, confirmed, playing, ready, buffer, overlay, panel, follow bool) {
	s := live
	if s == nil {
		return
	}
	diagnosticMedia(host,source,positionUS,target,confirmed,playing,ready,buffer,overlay,panel,follow)
 if !(host > 0 && source > 0 && target && confirmed && playing && ready && !buffer && captureRange(positionUS)) {
		if s.host == host {
			s.active = false
		}
		return
	}
	at := s.now()
	flags := 0
	if overlay {
		flags |= 1
	}
	if panel {
		flags |= 2
	}
	if follow {
		flags |= 4
	}
	if !s.active || s.source != source || s.host != host || s.flags != flags || positionUS < s.media || positionUS-s.media > 2e6 {
		s.reset(host, source, at)
	}
	s.media, s.age, s.flags = positionUS, at, flags
 jointNote(s,jointClock,positionUS)
}
func Size(source int64, w, h int) {
 diagnosticSize(source,w,h)
	if s := live; s != nil && s.active && s.source == source {
		s.vw, s.vh = w, h
	}
}
func Watching(host int64) bool { return live != nil && live.active && live.host == host && host > 0 }
func InPlayer() bool           { return live != nil && live.active && live.currentHost == live.host }
func Detailed() bool           { return live != nil && live.active && live.mode == "phases" }

// Tag the stock disjoint query when its original begin succeeds. Results may
// arrive later; the tag is never used to request another query or a flush.
func TagGPU(host, chain, frame int64) GPUFrame {
 if live!=nil{live.diagnostic.GPUTags++}
	if !Watching(host) || !Detailed() {
		return GPUFrame{}
	}
	live.diagnostic.GPUAccepted++
 return GPUFrame{live.epoch, host, chain, frame}
}
func GPUResult(frame GPUFrame, ticks, frequency uint64) {
 if live!=nil{live.diagnostic.GPUResults++}
	s := live
	if s == nil || frame.Epoch == 0 {
		return
	}
	if len(s.gpu) == cap(s.gpu) {
		s.gpuDropped++
		return
	}
	s.gpu = append(s.gpu, GPURead{frame, ticks, frequency, s.now()})
 s.diagnostic.GPURecorded++
}

// Tokens carry their capture epoch. A seek or a new source can invalidate
// outstanding outer scopes while a window message is dispatched.
type Token struct {
	epoch    int64
	previous Phase
	depth    int
}

func Begin(p Phase, yes bool) Token {
	if !yes || !Detailed() {
		return Token{}
	}
	s := live
	s.cut(s.now())
	s.depth++
	oldest := s.phase
	s.phase = p
	return Token{s.epoch, oldest, s.depth}
}
func (t Token) End() {
	s := live
	if t.epoch == 0 || s == nil || !s.active || s.epoch != t.epoch {
		return
	}
	if s.depth != t.depth {
		s.invalid = true
		return
	}
	s.cut(s.now())
	s.phase = t.previous
	s.depth--
}

type HostToken struct {
	token       Token
	epoch, prev int64
}

func HostFrame(id int64) HostToken {
 diagnosticHost(id);DiagnosticHeartbeat()
	s := live
	if s == nil || !s.active {
		return HostToken{}
	}
	t := HostToken{epoch: s.epoch, prev: s.currentHost}
	s.currentHost = id
	p := OtherWindow
	if id == s.host {
		p = Player
		Count(HostArrival, true)
	}
	t.token = Begin(p, true)
	return t
}
func (t HostToken) End() {
	t.token.End()
	if s := live; s != nil && t.epoch > 0 && s.epoch == t.epoch {
		if s.currentHost==s.host{jointNote(s,jointUI,0)}
 s.currentHost = t.prev
	}
}
func Count(evt Event, yes bool) {
	if yes && Detailed() {
		live.counts[evt]++
	}
}
func Labels(n int) {
	if InPlayer() && Detailed() {
		live.counts[OverlayLabels] += int64(n)
	}
}
func Poll(hr uintptr, changed bool, pts int64) {
	if !InPlayer() || !Detailed() {
		return
	}
	live.counts[FrameCall]++
	if hr == 0 {
		live.counts[FreshTick]++
	}
	if changed {
		live.counts[Published]++
		live.pts = pts
	}
}
func Drawing(host, frame int64, w, h int) Draw {
 if live!=nil{live.diagnostic.DrawingCalls++}
	if !Watching(host) {
		return Draw{}
	}
	s := live
	return Draw{AcquisitionSeq:AcquisitionSequence(),Comparison:s.comparison,Activity:s.activity,TransferPTS: s.pts, Published: s.counts[Published], OverlayPasses: s.counts[Overlay], OverlayLabels: s.counts[OverlayLabels],
		Host: host, Source: s.source, Epoch: s.epoch, Frame: frame, At: s.now(), ClockAt: s.age, MediaUS: s.media, Flags: s.flags, VideoW: s.vw, VideoH: s.vh, W: w, H: h}
}

// Both measured modes take the identical CPU and DXGI observations. Cut the
// partition BEFORE them: their measured wall time belongs to the next submission.
func Submit(host, chain, frame int64, draw Draw, eligible bool, hr uint32, read func() Stats) {
 if live!=nil{live.diagnostic.SubmitCalls++}
	if !Watching(host) {
		return
	}
	s := live
	at := s.now()
	if s.mode == "phases" {
		s.cut(at)
	}
	row := Sample{AcquisitionSeq:AcquisitionSequence(),Seq: int64(len(s.rows) + s.dropped), Host: host, Chain: chain, Frame: frame, Epoch: s.epoch, At: at, Draw: draw, PresentHR: hr, PTS: s.pts, Phases: s.wall, Counts: s.counts}
	row.Eligible = eligible && hr == 0 && chain > 0 && draw.Epoch == s.epoch && draw.Host == host && draw.Frame == frame
	row.PumpThread = s.thread != 0 && currentID() == s.thread
	row.Kernel, row.User = -1, -1
	if row.PumpThread {
		row.Kernel, row.User = threadTime()
	}
	row.AfterCPU = s.now()
	if row.Eligible {
		row.Stats = read()
 NaturalStats(host,chain,frame,row.Stats)
	}
	row.AfterQuery = s.now()
	if s.mode == "phases" {
		s.wall[Query] += row.AfterQuery - at
		s.last = row.AfterQuery
	}
	if len(s.rows) < cap(s.rows) {
		s.rows = append(s.rows, row)
 diagnosticRow(row)
	} else {
		s.dropped++
	}
 DiagnosticHeartbeat()
}
