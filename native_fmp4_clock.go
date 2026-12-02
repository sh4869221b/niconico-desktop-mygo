package main

import (
	"encoding/binary"
	"math"
)

const fmp4MaxBoxes = 4096
const fmp4MaxSamples = 32768

type fmp4Init struct {
	track, scale, defaultDuration uint32
	media                         string
}

type fmp4Span struct {
	track                        uint32
	firstBase, lastBase, maxBase int64
	firstPTS, endPTS, endDTS     int64
	fragments, backward, samples int
	timed                        bool
}

type fmp4Box struct {
	kind string
	end  int64
}

// Only fixed-size box headers, clock fields and one trun record occupy scratch.
// mdat, codec configuration, integrity and encryption boxes are skipped.
type fmp4Clock struct {
	limit, offset, leafStart, leafEnd int64
	stack                             [5]fmp4Box
	depth, boxes                      int
	scratch                           [32]byte
	used, need                        int
	leaf, failure                     string
	init, inherited                   fmp4Init
	trexTrack, trexDuration           uint32
	sawTrak                           bool
	sawData                           bool
	sawHandler                        bool
	span                              fmp4Span

	track, duration uint32
	base, nextDTS   int64
	haveBase        bool
	fragmentSamples int

	runFlags         uint32
	runVersion       byte
	runSize, runLeft int
	runReady         bool
	sampleBudget     int
}

func newFMP4Clock(length int64, inherited fmp4Init) *fmp4Clock {
	return &fmp4Clock{limit: length, inherited: inherited}
}

func (p *fmp4Clock) read(b []byte) {
	for len(b) > 0 && p.failure == "" {
		if p.leaf != "" {
			chunk := b[:min(int64(len(b)), p.leafEnd-p.offset)]
			p.readLeaf(chunk)
			p.offset += int64(len(chunk))
			b = b[len(chunk):]
			if p.offset == p.leafEnd {
				if p.failure == "" && (p.need != 0 || p.runLeft != 0) {
					p.failure = "short-clock-box"
				}
				p.leaf = ""
				p.runReady = false
			}
			continue
		}
		parentEnd, parent := p.limit, ""
		for p.depth > 0 && p.stack[p.depth-1].end == p.offset && p.used == 0 {
			if p.stack[p.depth-1].kind == "traf" {
				p.finishFragment()
			}
			p.depth--
		}
		if p.depth > 0 {
			parentEnd, parent = p.stack[p.depth-1].end, p.stack[p.depth-1].kind
		}
		if p.used == 0 {
			p.need = 8
		}
		if int64(p.need-p.used) > parentEnd-p.offset {
			p.failure = "bad-box-boundary"
			return
		}
		n := copy(p.scratch[p.used:p.need], b)
		p.used += n
		p.offset += int64(n)
		b = b[n:]
		if p.used < p.need {
			continue
		}
		size := uint64(binary.BigEndian.Uint32(p.scratch[:4]))
		if size == 1 && p.need == 8 {
			p.need = 16
			if parentEnd-p.offset < 8 {
				p.failure = "bad-extended-size"
			}
			continue
		}
		headerSize := uint64(p.need)
		if p.need == 16 {
			size = binary.BigEndian.Uint64(p.scratch[8:16])
		}
		if size < headerSize || size-headerSize > uint64(parentEnd-p.offset) {
			p.failure = "bad-box-size"
			return
		}
		p.boxes++
		if p.boxes > fmp4MaxBoxes {
			p.failure = "box-cap"
			return
		}
		end := p.offset + int64(size-headerSize)
		if parent == "" && string(p.scratch[4:8]) == "mdat" && end > p.offset {
			p.sawData = true
		}
		kind := fmp4Child(parent, p.scratch[4:8])
		p.used, p.need = 0, 0
		switch kind {
		case "moov", "trak", "mdia", "mvex", "moof", "traf":
			if kind == "traf" {
				p.track, p.duration, p.fragmentSamples = 0, 0, 0
				p.haveBase = false
			}
			if kind == "trak" {
				if p.sawTrak {
					p.failure = "multiple-init-tracks"
					return
				}
				p.sawTrak = true
			}
			p.stack[p.depth] = fmp4Box{kind, end}
			p.depth++
		case "skip":
			if end > p.offset {
				p.leaf, p.leafEnd = kind, end
			}
		default:
			if end-p.offset < 4 {
				p.failure = "short-clock-box"
				return
			}
			p.leaf, p.leafStart, p.leafEnd, p.need = kind, p.offset, end, 4
		}
	}
}

func fmp4Child(parent string, name []byte) string {
	switch parent {
	case "":
		switch string(name) {
		case "moov":
			return "moov"
		case "moof":
			return "moof"
		}
	case "moov":
		switch string(name) {
		case "trak":
			return "trak"
		case "mvex":
			return "mvex"
		}
	case "trak":
		switch string(name) {
		case "tkhd":
			return "tkhd"
		case "mdia":
			return "mdia"
		}
	case "mdia":
		switch string(name) {
		case "mdhd":
			return "mdhd"
		case "hdlr":
			return "hdlr"
		}
	case "mvex":
		if string(name) == "trex" {
			return "trex"
		}
	case "moof":
		if string(name) == "traf" {
			return "traf"
		}
	case "traf":
		switch string(name) {
		case "tfhd":
			return "tfhd"
		case "tfdt":
			return "tfdt"
		case "trun":
			return "trun"
		}
	}
	return "skip"
}

func (p *fmp4Clock) readLeaf(b []byte) {
	for p.need > 0 && len(b) > 0 && p.failure == "" {
		n := copy(p.scratch[p.used:p.need], b)
		b = b[n:]
		p.used += n
		if p.used < p.need {
			return
		}
		s := p.scratch[:p.used]
		if p.leaf == "trun" && p.runReady {
			p.readSample(s)
			p.runLeft--
			p.used = 0
			if p.runLeft == 0 {
				p.need = 0
			}
			continue
		}
		if p.used == 4 {
			p.clockPrefix(s)
			if int64(p.need) > p.leafEnd-p.leafStart {
				p.failure = "short-clock-box"
			}
			continue
		}
		p.clockFields(s)
	}
}

func (p *fmp4Clock) clockPrefix(b []byte) {
	flags := binary.BigEndian.Uint32(b) & 0xffffff
	version := b[0]
	if version > 1 || (version == 1 && (p.leaf == "hdlr" || p.leaf == "trex" || p.leaf == "tfhd")) {
		p.failure = "clock-version"
		return
	}
	minimum := 0
	switch p.leaf {
	case "tkhd":
		minimum = 84
		p.need = 16
		if version == 1 {
			minimum, p.need = 96, 24
		}
	case "mdhd":
		minimum = 24
		p.need = 16
		if version == 1 {
			minimum, p.need = 36, 24
		}
	case "hdlr":
		minimum = 24
		p.need = 12
	case "trex":
		minimum = 24
		p.need = 16
	case "tfhd":
		if flags & ^uint32(0x03003b) != 0 {
			p.failure = "tfhd-flags"
			return
		}
		p.need = 8
		if flags&1 != 0 {
			p.need += 8
		}
		if flags&2 != 0 {
			p.need += 4
		}
		if flags&8 != 0 {
			p.need += 4
		}
		if flags&16 != 0 {
			p.need += 4
		}
		if flags&32 != 0 {
			p.need += 4
		}
	case "tfdt":
		p.need = 8
		if version == 1 {
			p.need = 12
		}
	case "trun":
		if flags & ^uint32(0x000f05) != 0 || flags&0x404 == 0x404 {
			p.failure = "trun-flags"
			return
		}
		p.need = 8
		if flags&1 != 0 {
			p.need += 4
		}
		if flags&4 != 0 {
			p.need += 4
		}
	}
	length := p.leafEnd - p.leafStart
	if length < int64(minimum) || (p.leaf == "tfhd" || p.leaf == "tfdt") && length != int64(p.need) {
		p.failure = "invalid-clock-box-size"
	}
}

func (p *fmp4Clock) clockFields(b []byte) {
	u32 := binary.BigEndian.Uint32
	flags := u32(b) & 0xffffff
	switch p.leaf {
	case "tkhd":
		track := u32(b[len(b)-4:])
		if p.init.track != 0 || track == 0 {
			p.failure = "ambiguous-init"
			return
		}
		p.init.track = track
	case "mdhd":
		scale := u32(b[len(b)-4:])
		if p.init.scale != 0 || scale == 0 {
			p.failure = "ambiguous-init"
			return
		}
		p.init.scale = scale
	case "hdlr":
		if p.sawHandler {
			p.failure = "ambiguous-init"
			return
		}
		p.sawHandler = true
		switch string(b[8:12]) {
		case "soun":
			p.init.media = "audio"
		case "vide":
			p.init.media = "video"
		}
	case "trex":
		if p.trexTrack != 0 || u32(b[4:8]) == 0 {
			p.failure = "ambiguous-init"
			return
		}
		p.trexTrack, p.trexDuration = u32(b[4:8]), u32(b[12:16])
	case "tfhd":
		if p.track != 0 || p.haveBase || flags&0x010000 != 0 {
			p.failure = "ambiguous-tfhd"
			return
		}
		p.track = u32(b[4:8])
		if p.track == 0 {
			p.failure = "zero-track-id"
			return
		}
		def := p.inherited
		if p.init.track != 0 {
			def = p.init
			if p.trexTrack == p.init.track {
				def.defaultDuration = p.trexDuration
			}
		}
		if def.track == p.track {
			p.duration = def.defaultDuration
		}
		i := 8
		if flags&1 != 0 {
			i += 8
		}
		if flags&2 != 0 {
			i += 4
		}
		if flags&8 != 0 {
			p.duration = u32(b[i : i+4])
		}
	case "tfdt":
		if p.haveBase || p.track == 0 {
			p.failure = "ambiguous-tfdt"
			return
		}
		var base uint64
		if b[0] == 0 {
			base = uint64(u32(b[4:8]))
		} else {
			base = binary.BigEndian.Uint64(b[4:12])
		}
		if base > math.MaxInt64 {
			p.failure = "clock-overflow"
			return
		}
		p.base, p.nextDTS, p.haveBase = int64(base), int64(base), true
	case "trun":
		if !p.haveBase {
			p.failure = "missing-tfdt"
			return
		}
		rawCount := u32(b[4:8])
		if rawCount > uint32(fmp4MaxSamples-p.sampleBudget) {
			p.failure = "sample-cap"
			return
		}
		count := int(rawCount)
		p.sampleBudget += count
		p.fragmentSamples += count
		p.runFlags, p.runVersion, p.runSize = flags, b[0], 0
		for _, bit := range []uint32{0x100, 0x200, 0x400, 0x800} {
			if flags&bit != 0 {
				p.runSize += 4
			}
		}
		if int64(len(b)+count*p.runSize) != p.leafEnd-p.leafStart {
			p.failure = "invalid-trun-size"
			return
		}
		if p.runSize == 0 {
			for range count {
				p.readSample(nil)
				if p.failure != "" || p.nextDTS < 0 {
					break
				}
			}
		} else if count > 0 {
			p.used, p.need, p.runReady, p.runLeft = 0, p.runSize, true, count
			return
		}
	}
	p.used, p.need = 0, 0
}

func (p *fmp4Clock) readSample(b []byte) {
	duration := p.duration
	if p.runFlags&0x100 != 0 {
		duration = binary.BigEndian.Uint32(b[:4])
	}
	if duration == 0 || p.nextDTS < 0 {
		p.nextDTS = -1 // clock starts still usable without durations
		return
	}
	var offset int64
	if p.runFlags&0x800 != 0 {
		raw := binary.BigEndian.Uint32(b[len(b)-4:])
		offset = int64(raw)
		if p.runVersion == 1 {
			offset = int64(int32(raw))
		}
	}
	if p.nextDTS > math.MaxInt64-int64(duration)-max(offset, 0) {
		p.failure = "clock-overflow"
		return
	}
	start := p.nextDTS + offset
	end := start + int64(duration)
	if p.span.samples == 0 {
		p.span.firstPTS, p.span.endPTS = start, end
	} else {
		p.span.firstPTS, p.span.endPTS = min(p.span.firstPTS, start), max(p.span.endPTS, end)
	}
	p.nextDTS += int64(duration)
	p.span.samples++
}

func (p *fmp4Clock) finishFragment() {
	if p.failure != "" {
		return
	}
	s := &p.span
	if !p.haveBase || p.fragmentSamples == 0 || (s.track != 0 && s.track != p.track) {
		p.failure = "unknown-fragment-clock"
		return
	}
	if s.fragments == 0 {
		s.track, s.firstBase, s.timed = p.track, p.base, true
	} else if p.base < s.lastBase {
		s.backward++
	}
	s.lastBase, s.maxBase = p.base, max(s.maxBase, p.base)
	s.timed = s.timed && p.nextDTS >= 0
	s.endDTS = max(s.endDTS, p.nextDTS)
	s.fragments++
}

func (p *fmp4Clock) finish() {
	// Closures can coincide with the last byte, with no next call to read.
	if p.failure == "" && p.offset == p.limit && p.leaf == "" && p.used == 0 {
		for p.depth > 0 && p.stack[p.depth-1].end == p.offset {
			if p.stack[p.depth-1].kind == "traf" {
				p.finishFragment()
			}
			p.depth--
		}
	}
	if p.failure == "" && (p.offset != p.limit || p.leaf != "" || p.used != 0 || p.depth != 0) {
		p.failure = "partial-box-stream"
	}
	if p.init.track == p.trexTrack {
		p.init.defaultDuration = p.trexDuration
	}
}
