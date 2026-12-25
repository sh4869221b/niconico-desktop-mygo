// Package delivery interprets Niconico's stream metadata and HLS playlists.
// It has no HTTP client, cookie store, playback state or UI dependencies.
package delivery

import (
	"cmp"
	"slices"
)

// Track is the service's description of one video or audio track.
type Track struct {
	ID           string
	IsAvailable  bool
	QualityLevel int
}

// Quality selects the combinations to request from the service.
type Quality uint8

const (
	Auto Quality = iota
	Economy
	High
)

// Outputs returns all permitted pairs for Auto and a single pair for
// a manual choice. Ranking uses the service's quality level.
func Outputs(videos, audios []Track, quality Quality) [][2]string {
	v, a := available(videos), available(audios)
	if len(v) == 0 || len(a) == 0 {
		return nil
	}
	if quality == Economy {
		return [][2]string{{v[0].ID, a[0].ID}}
	}
	if quality == High {
		return [][2]string{{v[len(v)-1].ID, a[len(a)-1].ID}}
	}
	var outputs [][2]string
	for _, video := range v {
		for _, audio := range a {
			outputs = append(outputs, [2]string{video.ID, audio.ID})
		}
	}
	return outputs
}

// Keep the first occurrence of each available ID. Equal quality levels
// retain their order in the response. Never reorder the input slices.
func available(tracks []Track) []Track {
	var out []Track
	seen := map[string]bool{}
	for _, track := range tracks {
		if track.IsAvailable && track.ID != "" && !seen[track.ID] {
			out = append(out, track)
			seen[track.ID] = true
		}
	}
	slices.SortStableFunc(out, func(a, b Track) int {
		return cmp.Compare(a.QualityLevel, b.QualityLevel)
	})
	return out
}
