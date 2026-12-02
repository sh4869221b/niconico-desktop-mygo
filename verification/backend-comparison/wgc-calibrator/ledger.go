package main

import "math/bits"

const (
	width       = 360
	height      = 208
	cropX       = 24
	cropY       = 56
	cropWidth   = 288
	cropHeight  = 80
	markerCount = 90
	bootstrap   = 127
)

var markerRows = [2]int{8, 56}

// The rows have distinct tags and checksums. Both encode the same ID and run
// nonce into the same image; neither is an independently advancing heartbeat.
func markerWord(id int, nonce uint16, row int) uint32 {
	tag := nonce ^ [2]uint16{0xbd3e, 0x6829}[row]
	payload := uint32(tag)<<8 | uint32(id)
	crc := [2]byte{0x93, 0x51}[row]
	for i := 0; i < 3; i++ {
		crc ^= byte(payload >> (8 * i))
		for bit := 0; bit < 8; bit++ {
			if crc&0x80 != 0 {
				crc = (crc << 1) ^ 0x07
			} else {
				crc <<= 1
			}
		}
	}
	return payload<<8 | uint32(crc)
}

func paint(pixels []uint32, id int, nonce uint16) {
	for i := range pixels {
		pixels[i] = 0xff606060
	}
	for row, center := range markerRows {
		word := markerWord(id, nonce, row)
		for b := 0; b < 32; b++ {
			color := uint32(0xff101010)
			if word>>b&1 != 0 {
				color = 0xfff0f0f0
			}
			x := cropX + 16 + b*8
			y := cropY + center
			for py := y - 3; py <= y+3; py++ {
				for px := x - 3; px <= x+3; px++ {
					pixels[py*width+px] = color
				}
			}
		}
	}
}

func readMarker(crop []byte, stride int, nonce uint16, row int) (int, bool) {
	var word uint32
	for b := 0; b < 32; b++ {
		i := markerRows[row]*stride + (16+b*8)*4
		level := (int(crop[i]) + int(crop[i+1]) + int(crop[i+2])) / 3
		switch {
		case level >= 180:
			word |= 1 << b
		case level > 65:
			return 0, false
		}
	}
	id := int(word>>8) & 0xff
	return id, (id < markerCount || id == bootstrap) && word == markerWord(id, nonce, row)
}

type attempt struct {
	Enter   int64  `json:"enter_qpc"`
	Return  int64  `json:"return_qpc"`
	HRESULT uint32 `json:"hresult"`
}

type produced struct {
	ID        int       `json:"id"`
	Generated int64     `json:"generated_qpc"`
	Submitted int64     `json:"draw_submitted_qpc"`
	GPU       int64     `json:"gpu_done_observed_qpc,omitempty"`
	Present   []attempt `json:"present"`
}

type acquisition struct {
	Seq         int    `json:"seq"`
	RawTime     int64  `json:"frame_time_100ns"`
	Frame       int64  `json:"frame_qpc"`
	Acquired    int64  `json:"acquired_qpc"`
	Released    int64  `json:"released_qpc"`
	Readback    int64  `json:"readback_started_qpc,omitempty"`
	Decode      int64  `json:"decode_started_qpc,omitempty"`
	Outcome     string `json:"outcome"`
	ID          *int   `json:"marker_id,omitempty"`
	Independent *int   `json:"independent_marker_id,omitempty"`
}

func (a *acquisition) classify(crop []byte, stride int, nonce uint16) {
	primary, pOK := readMarker(crop, stride, nonce, 0)
	secondary, sOK := readMarker(crop, stride, nonce, 1)
	switch {
	case pOK && sOK && primary == bootstrap && secondary == bootstrap:
		a.Outcome = "no-content-marker"
	case pOK && primary != bootstrap && (!sOK || primary == secondary):
		a.Outcome, a.ID = "decoded", &primary
		if sOK {
			a.Independent = &secondary
		}
	default:
		a.Outcome = "unreadable"
		// A disagreeing primary invalidates attribution. Only an unreadable
		// primary and an intact second row prove this ID was acquired.
		if !pOK && sOK && secondary != bootstrap {
			a.Independent = &secondary
		}
	}
}

type clockLedger struct {
	SameAxis  bool           `json:"same_qpc_axis_verified"`
	Gate      bool           `json:"original_clock_gate_passed"`
	Anchor    bool           `json:"anchor_valid"`
	Stable    bool           `json:"frequency_stable"`
	Frequency int64          `json:"qpc_frequency_hz"`
	LeadUS    uint64         `json:"max_lead_us"`
	AgeUS     uint64         `json:"max_age_us"`
	Media     bool           `json:"app_media_anchor_used"`
	Errors    map[string]int `json:"errors"`
}

type report struct {
	Schema     string          `json:"schema"`
	Scope      map[string]bool `json:"scope"`
	FPS        int             `json:"planned_fps"`
	Plan       []int           `json:"planned_ids"`
	ProducerHz int64           `json:"producer_qpc_frequency_hz"`
	CaptureHz  int64           `json:"observer_qpc_frequency_hz"`
	Clock      clockLedger     `json:"normalized_clock"`
	Producer   []produced      `json:"producer"`
	Frames     []acquisition   `json:"acquisitions"`
	Normal     string          `json:"synthetic_normal"`
	Observed   int             `json:"observed_unique_count"`
	Attempted  bool            `json:"capture_started"`
	Failure    string          `json:"native_failure,omitempty"`
}

func tickRatio(a, b, denominator uint64) (value uint64, valid bool) {
	hi, lo := bits.Mul64(a, b)
	if hi >= denominator {
		return 0, false
	}
	value, _ = bits.Div64(hi, lo, denominator)
	return value, true
}

func (r *report) finishClock(finalProducerHz, finalCaptureHz int64) {
	// WinRT TimeSpan.Duration is signed 100 ns. SystemRelativeTime uses QPC.
	// Require this scale and epoch to agree with live QPC readings, without
	// fitting an offset from the same captures.
	hz := r.CaptureHz
	c := clockLedger{
		Frequency: hz,
		Stable:    hz > 0 && hz == r.ProducerHz && hz == finalProducerHz && hz == finalCaptureHz,
		Errors:    map[string]int{"getter": 0, "qpc": 0, "invalid": 0, "nonmonotonic": 0, "post_copy": 0},
	}
	var previous int64
	for i := range r.Frames {
		a := &r.Frames[i]
		if a.Acquired <= 0 || a.Released <= 0 {
			c.Errors["qpc"]++
		}
		if a.Released < a.Acquired {
			c.Errors["post_copy"]++
		}
		if a.RawTime <= 0 {
			c.Errors["getter"]++
			continue
		}
		ticks, ok := tickRatio(uint64(a.RawTime), uint64(hz), 10_000_000)
		if !ok || ticks == 0 || ticks >= 1<<63 {
			c.Errors["invalid"]++
			continue
		}
		a.Frame = int64(ticks)
		if a.Frame < previous {
			c.Errors["nonmonotonic"]++
		}
		previous = a.Frame
		if a.Acquired <= 0 || hz <= 0 {
			continue
		}
		delta, limit, largest := a.Acquired-a.Frame, uint64(2_000_000), &c.AgeUS
		if delta < 0 {
			delta, limit, largest = -delta, 1000, &c.LeadUS
		}
		us, valid := tickRatio(uint64(delta), 1_000_000, uint64(hz))
		ticksLimit, limitOK := tickRatio(uint64(hz), limit, 1_000_000)
		if !valid || !limitOK || uint64(delta) > ticksLimit {
			c.Errors["invalid"]++
		}
		*largest = max(*largest, us)
	}
	valid := c.Stable && len(r.Frames) > 0
	for _, count := range c.Errors {
		valid = valid && count == 0
	}
	c.SameAxis, c.Anchor, c.Gate = valid, valid, valid
	r.Clock = c
}

func (r *report) judgeNormal() {
	r.Normal = "unknown"
	r.Observed = 0
	valid := r.Clock.Gate && len(r.Plan) == markerCount && len(r.Producer) == markerCount && r.Failure == ""
	for _, ok := range r.Scope {
		valid = valid && ok
	}
	for i, id := range r.Plan {
		valid = valid && i == id
	}
	var lastProduced int64
	for i, row := range r.Producer {
		if row.ID != i || row.Generated <= 0 || row.Generated < lastProduced || row.Submitted < row.Generated ||
			len(row.Present) != 1 || row.Present[0].HRESULT != 0 ||
			row.Present[0].Enter < row.Submitted || row.Present[0].Return < row.Present[0].Enter {
			valid = false
		}
		lastProduced = row.Generated
	}
	seen := [markerCount]bool{}
	last := -1
	var lastAcquired int64
	for i, row := range r.Frames {
		if row.Seq != i+1 || row.Acquired < 1 || row.Acquired < lastAcquired || row.Released < row.Acquired ||
			(row.Outcome != "readback-dropped" && (row.Readback < row.Released || row.Decode < row.Readback)) {
			valid = false
		}
		lastAcquired = row.Acquired
		if row.Outcome == "no-content-marker" && last < 0 {
			continue
		}
		if row.Outcome != "decoded" || row.ID == nil || *row.ID < 0 || *row.ID >= markerCount {
			valid = false
			continue
		}
		id := *row.ID
		if !seen[id] {
			seen[id] = true
			r.Observed++
		}
		if row.Independent == nil || *row.Independent != id || id < last ||
			id >= len(r.Producer) || row.Frame < r.Producer[id].Submitted {
			valid = false
		}
		last = id
	}
	if valid && last == markerCount-1 && r.Observed == markerCount {
		r.Normal = "matched-self-window-normal-only"
	}
}
