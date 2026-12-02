package compareoutput

import "math"

const mfTickLimit = 8192

// MFTick records one application poll. PTS is meaningful for S_OK; the
// generation belongs to the successfully copied texture, not the ring slot.
type MFTick struct {
	Seq        int    `json:"seq"`
	QPC        int64  `json:"tick_return_qpc"`
	HRESULT    uint32 `json:"tick_hresult"`
	PTS        int64  `json:"pts_100ns"`
	Startup    bool   `json:"startup,omitempty"`
	Transfer   string `json:"transfer,omitempty"`
	TransferAt int64  `json:"transfer_return_qpc,omitempty"`
	AcquireHR  uint32 `json:"acquire_hresult,omitempty"`
	CopyHR     uint32 `json:"copy_hresult,omitempty"`
	ReleaseHR  uint32 `json:"release_hresult,omitempty"`
	Generation int    `json:"generation,omitempty"`
	SelectedAt int64  `json:"selected_qpc,omitempty"`
	ReachedAt  int64  `json:"renderer_ref_qpc,omitempty"`

	image, version uint64
}

type MFStages struct {
	Ticks  []MFTick `json:"ticks"`
	Closed int64    `json:"closed_qpc,omitempty"`
	Reason string   `json:"failure,omitempty"`
	Clock  *MFClock `json:"media_clock,omitempty"`

	owner      uint64
	generation int
	textures   map[uint64]*MFTick
}

type MFClock struct {
	Samples []MFClockSample `json:"samples"`
	Reason  string          `json:"failure,omitempty"`
}

type MFClockSample struct {
	Seq      int   `json:"seq"`
	Enter    int64 `json:"enter_qpc"`
	Return   int64 `json:"return_qpc"`
	Position int64 `json:"position_100ns"`
	Valid    bool  `json:"position_valid"`
}

func (m *MFStages) EnableClock() {
	m.Clock = &MFClock{Samples: make([]MFClockSample, 0, mfTickLimit)}
}

// SampleClock attaches one independent read to the existing poll. Capture
// occurs after the poll's transfer so the extra call cannot delay that copy.
func (m *MFStages) SampleClock(row *MFTick, enter, returned int64, seconds float64) {
	c := m.Clock
	if c == nil || c.Reason != "" {
		return
	}
	if row == nil || row.Startup || len(m.Ticks) == 0 || row != &m.Ticks[len(m.Ticks)-1] ||
		enter < max(row.QPC, row.TransferAt) || enter <= 0 || returned < enter || len(c.Samples) == cap(c.Samples) ||
		(len(c.Samples) > 0 && row.Seq <= c.Samples[len(c.Samples)-1].Seq) {
		c.Reason = "mf-media-clock-unpaired"
		return
	}
	s := MFClockSample{Seq: row.Seq, Enter: enter, Return: returned}
	// Keep nonfinite or out-of-range values out of the fixture receipt.
	if seconds >= 0 && seconds <= 60 {
		s.Position, s.Valid = int64(math.Round(seconds*10_000_000)), true
	}
	c.Samples = append(c.Samples, s)
}

func newMFStages() *MFStages {
	return &MFStages{Ticks: make([]MFTick, 0, mfTickLimit), textures: make(map[uint64]*MFTick, 3)}
}

func (m *MFStages) fail(reason string) {
	if m.Reason == "" {
		m.Reason = reason
	}
}

func (m *MFStages) Poll(owner uint64, hr uint32, pts, qpc int64, startup bool) *MFTick {
	if m.Closed != 0 || owner == 0 || (m.owner != 0 && m.owner != owner) {
		m.fail("mf-engine-changed")
		return nil
	}
	m.owner = owner
	if len(m.Ticks) == cap(m.Ticks) {
		m.fail("mf-tick-ledger-full")
		return nil
	}
	if hr != 0 {
		pts = 0 // MF does not supply a frame PTS for an unsuccessful poll.
	}
	if qpc <= 0 {
		m.fail("mf-qpc-invalid")
	}
	m.Ticks = append(m.Ticks, MFTick{Seq: len(m.Ticks) + 1, QPC: qpc, HRESULT: hr, PTS: pts, Startup: startup})
	return &m.Ticks[len(m.Ticks)-1]
}

func (m *MFStages) Transfer(row *MFTick, texture uint64, stage string, qpc int64, acquire, copyHR, release uint32) {
	if row == nil || len(m.Ticks) == 0 || row.HRESULT != 0 || row.TransferAt != 0 || row != &m.Ticks[len(m.Ticks)-1] {
		m.fail("mf-transfer-unpaired")
		return
	}
	if qpc <= 0 || qpc < row.QPC {
		m.fail("mf-qpc-invalid")
	}
	row.Transfer, row.TransferAt = stage, qpc
	row.AcquireHR, row.CopyHR, row.ReleaseHR = acquire, copyHR, release
	if texture != 0 {
		delete(m.textures, texture)
	}
	if stage == "copied" {
		if texture == 0 || acquire != 0 || copyHR != 0 || release != 0 {
			m.fail("mf-transfer-identity-invalid")
			return
		}
		m.generation++
		row.Generation = m.generation
		m.textures[texture] = row
	}
}

func (m *MFStages) Select(texture, image, version uint64, qpc int64) {
	row := m.textures[texture]
	if row == nil || row.SelectedAt != 0 || image == 0 || qpc <= 0 || qpc < row.TransferAt {
		m.fail("mf-selected-image-unpaired")
		return
	}
	row.SelectedAt, row.image, row.version = qpc, image, version
}

func (m *MFStages) Reference(texture, image, version uint64, stamp func() int64) int {
	row := m.textures[texture]
	if row == nil || row.SelectedAt == 0 || row.image != image || row.version != version {
		m.fail("mf-renderer-image-unpaired")
		return 0
	}
	if row.ReachedAt == 0 {
		row.ReachedAt = stamp()
		if row.ReachedAt < row.SelectedAt {
			m.fail("mf-qpc-invalid")
		}
	}
	return row.Generation
}

func (m *MFStages) Close(owner uint64, qpc int64) {
	if m.owner != owner || m.Closed != 0 || qpc <= 0 {
		m.fail("mf-closure-unverified")
		return
	}
	m.Closed = qpc
}
