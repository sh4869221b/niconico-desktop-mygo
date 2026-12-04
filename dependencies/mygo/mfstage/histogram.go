//go:build mygo_mf_stage_diag

package mfstage

import "time"

// Histogram scheme from the earlier MF GPU comparison (4369885).
// Quarter-millisecond upper-bound bins through 511.75 ms and one tail
// bin. The maximum and the count at or above 100 ms remain exact.
const bucketStep = 250 * time.Microsecond
const bucketCount = 2049

type histogram struct {
	bins        [bucketCount]uint32
	count, gaps int
	max         time.Duration
}

func (h *histogram) add(d time.Duration) {
	i := d / bucketStep
	if d%bucketStep != 0 {
		i++
	}
	h.bins[min(i, bucketCount-1)]++
	h.count++
	if d >= 100*time.Millisecond {
		h.gaps++
	}
	h.max = max(h.max, d)
}

func (h *histogram) percentile(percent int) float64 {
	rank := (percent*h.count + 99) / 100
	for i, n := range h.bins {
		rank -= int(n)
		if rank <= 0 {
			if i == bucketCount-1 {
				return milliseconds(h.max)
			}
			return milliseconds(min(time.Duration(i)*bucketStep, h.max))
		}
	}
	return 0
}

func (h *histogram) timing() intervalSummary {
	if h.count == 0 {
		return intervalSummary{}
	}
	return intervalSummary{Samples: h.count, AtLeast100MS: h.gaps, P95MS: h.percentile(95),
		P99MS: h.percentile(99), MaxMS: milliseconds(h.max)}
}

func milliseconds(d time.Duration) float64 { return float64(d) / float64(time.Millisecond) }

type intervalSummary struct {
	Samples      int     `json:"samples"`
	AtLeast100MS int     `json:"at_least_100_ms"`
	P95MS        float64 `json:"p95_upper_bound_ms"`
	P99MS        float64 `json:"p99_upper_bound_ms"`
	MaxMS        float64 `json:"max_ms"`
}
