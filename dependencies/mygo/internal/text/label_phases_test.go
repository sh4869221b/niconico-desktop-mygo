package text

import "testing"

func TestRefreshPhaseCache(t *testing.T) {
	key := glyphKey{id: 1234}
	sample := phaseCache{sampledAt: 1, entries: map[glyphKey]savedPhase{key: {}}, burst: true, pixels: make([]byte, phaseBytes)}
	step := func(frame uint64, lookups, hits int) {
		sample.lookups, sample.hits = lookups, hits
		sample.refreshSample(frame)
		if sample.hits != 0 || sample.lookups != 0 {
			t.Fatal("leaked counts to the next interval")
		}
	}
	// A few unused loads, frequent reuse, or a recently created
	// sample must not trigger a rebuild.
	step(7, 100, 0)
	step(14, 100, 0)
	step(102, 8, 0)
	step(108, 100, 5)
	step(111, 100, 50)
	step(117, 100, 0)
	if len(sample.entries) != 1 || len(sample.pixels) != phaseBytes {
		t.Fatal("discarded a useful or young sample")
	}
	step(125, 100, 0)
	if sample.sampledAt != 125 || len(sample.entries) != 0 || len(sample.pixels) != 0 || cap(sample.pixels) != phaseBytes {
		t.Fatal("did not recycle idle storage")
	}
	sample.entries[key] = savedPhase{}
	step(251, 100, 0)
	step(261, 100, 0)
	if len(sample.entries) != 1 {
		t.Fatal("flushed a sample with lots of room")
	}
}
