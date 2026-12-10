//go:build mygo_experiment_mpv

package video

// Clocks arrive independently. Each value carries its own wall observation
// time; the other clocks in a transition are cached, not simultaneous reads.
const (
	GuestCursor = iota
	GuestAudio
	GuestAudioReader
	GuestVideoReader
	GuestAudioEnd
	GuestVideoEnd
	guestClocks
)

type GuestPoint struct {
	Known      bool
	MS, WallMS int64
}
type GuestOutput struct {
	ReleasedWrites, FreshOffers, RepeatOffers, RedrawOffers, NoOffer, UnknownOffer, Handoffs, FreshHandoffs uint64
	LastFreshWallMS, LastHandoffWallMS                                                                      int64
	NativeWrites, SoftwareOrCopyWrites                                                                      uint64
	Decoder                                                                                                 string
}
type GuestMoment struct {
	WallMS             int64
	Clocks             [guestClocks]GuestPoint // cursor,audio,demux audio/video reader,demux audio/video end
	Output             GuestOutput
	Seeking, Buffering bool
}
type GuestStep struct {
	Before, After    GuestMoment
	BackMS           int64
	NextFreshHandoff *GuestMoment
}
type GuestClockRange struct {
	Valid, Missing, Backwards, BackOver250MS       uint64
	MinMS, MaxMS                                   int64
	First, Last                                    GuestPoint
	FirstBack, FirstOver250, LargestBack, LastBack *GuestStep
}
type GuestEvent struct {
	Known  bool
	WallMS int64
}
type GuestEvidence struct {
	Now                                                                       GuestMoment
	Ranges                                                                    [guestClocks]GuestClockRange
	FirstRestart, FirstPicture, FirstEOF, FirstEndFile, FirstReaderEOF, Close GuestEvent
	AtEOF, AtEndFile, AtReaderEOF                                             *GuestMoment
	EndEvents                                                                 int
	FirstEndReason, FirstEndError, EndReason, EndError                        *int32
	ReaderQueries, ReaderReplies, ReaderUnavailable                           int
	ReaderPending                                                             bool
	CacheBytesAtFirstReaderEOF, CacheForwardBytes                             *int64
	AnyUncleanEnd, QueueLost                                                  bool
	// First observations at or beyond predeclared cursor milestones.
	CursorMilestones [7]*GuestMoment
}
type GuestLedger struct {
	Data                         GuestEvidence
	previous                     [guestClocks]GuestMoment
	latestFresh, awaitingHandoff bool
}

// Clock observes every delivered value, including small regressions after
// millisecond quantization. An unavailable sample ends that clock's adjacency.
func (l *GuestLedger) Clock(which int, now, value int64, known bool) {
	m := &l.Data.Now
	m.WallMS = now
	old := m.Clocks[which]
	p := GuestPoint{Known: known, MS: value, WallMS: now}
	if !known {
		p.MS = 0
	}
	m.Clocks[which] = p
	r := &l.Data.Ranges[which]
	if !known {
		r.Missing++
		return
	}
	if r.Valid == 0 {
		r.First = p
		r.MinMS = value
		r.MaxMS = value
	}
	r.Valid++
	r.Last = p
	r.MinMS = min(r.MinMS, value)
	r.MaxMS = max(r.MaxMS, value)
	if old.Known && old.MS > value {
		step := GuestStep{Before: l.previous[which], After: *m, BackMS: old.MS - value}
		r.Backwards++
		if r.FirstBack == nil {
			r.FirstBack = &step
		}
		if step.BackMS > 250 {
			r.BackOver250MS++
			if r.FirstOver250 == nil {
				r.FirstOver250 = &step
			}
		}
		if r.LargestBack == nil || step.BackMS > r.LargestBack.BackMS {
			r.LargestBack = &step
		}
		r.LastBack = &step
		l.awaitingHandoff = true
	}
	if which == GuestCursor {
		for i, limit := range [...]int64{90000, 100000, 600000, 630000, 635000, 640000, 660000} {
			if value >= limit && l.Data.CursorMilestones[i] == nil {
				copy := *m
				l.Data.CursorMilestones[i] = &copy
			}
		}
	}
	l.previous[which] = *m
}
func (l *GuestLedger) Write(now int64, flags uint64, known bool, decoder string) {
	o := &l.Data.Now.Output
	o.ReleasedWrites++
	l.latestFresh = false
	o.Decoder = decoder
	switch decoder {
	case "native-d3d11va":
		o.NativeWrites++
	case "software", "d3d11va-copyback":
		o.SoftwareOrCopyWrites++
	}
	switch {
	case !known || flags & ^uint64(15) != 0:
		o.UnknownOffer++
	case flags&1 == 0:
		o.NoOffer++
	case flags&2 != 0:
		o.RedrawOffers++
	case flags&4 != 0:
		o.RepeatOffers++
	default:
		o.FreshOffers++
		l.latestFresh = true
		o.LastFreshWallMS = now
	}
}
func (l *GuestLedger) Handoff(now int64) {
	o := &l.Data.Now.Output
	o.Handoffs++
	o.LastHandoffWallMS = now
	if !l.latestFresh {
		return
	}
	o.FreshHandoffs++
	if !l.awaitingHandoff {
		return
	}
	l.awaitingHandoff = false
	m := l.Data.Now
	m.WallMS = now
	for i := range l.Data.Ranges {
		r := &l.Data.Ranges[i]
		for _, slot := range [...]**GuestStep{&r.FirstBack, &r.FirstOver250, &r.LargestBack, &r.LastBack} {
			if *slot == nil || (*slot).NextFreshHandoff != nil {
				continue
			}
			// Publish a new immutable record. An earlier snapshot may still
			// refer to the original step on a different thread.
			step := **slot
			step.NextFreshHandoff = &m
			*slot = &step
		}
	}
}
func (l *GuestLedger) First(slot *GuestEvent, now int64) {
	if slot.Known {
		return
	}
	// Known identifies observation of the event. The independent app cursor
	// (including its availability) remains in the terminal clock snapshot.
	*slot = GuestEvent{Known: true, WallMS: now}
}
