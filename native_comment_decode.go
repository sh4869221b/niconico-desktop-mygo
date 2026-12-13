package main

import (
	"errors"
	"slices"
	"strings"

	"github.com/sh4869221b/niconico-desktop-mygo/internal/commenttext"
)

const nativeCommentLimit = 15000

var errRepeatedCommentArray = errors.New("repeated comment array")

func decodeNativeCommentRows(data []byte, videoID string) ([]timedComment, error) {
	rows, err := streamCommentRows(data, videoID)
	if err != errRepeatedCommentArray {
		return rows, err
	}
	// encoding/json can merge repeated slices into their old elements,
	// including rows already filtered out. Replay that uncommon shape.
	return bulkCommentRows(data, videoID)
}

func bulkCommentRows(data []byte, videoID string) ([]timedComment, error) {
	response, err := decodeStreamJSON[struct {
		Threads []struct{ Comments []timedComment }
	}](data, false)
	if err != nil {
		return nil, err
	}
	rows := make([]timedComment, 0, 1024)
	for _, thread := range response.Threads {
		for _, row := range thread.Comments {
			if len(rows) == nativeCommentLimit {
				return rows, nil
			}
			rows = appendNativeComment(rows, row, videoID)
		}
	}
	return rows, nil
}

func appendNativeComment(rows []timedComment, row timedComment, videoID string) []timedComment {
	if row.VposMs < 0 || row.VposMs > 86_400_000 || strings.TrimSpace(row.Body) == "" {
		return rows
	}
	row.Body = commenttext.List(row.Body)
	if row.Body == "" {
		return rows
	}
	if len(row.UserID) != 0 {
		row.author = authorForComment(videoID, row.UserID, row.Commands)
		row.UserID = nil
	}
	return append(rows, row)
}

// Most responses consist of a few time-ordered threads. Merge them
// stably, and sort compact keys if the input is more disordered.
func sortCommentRows(rows []timedComment) {
	const _ = uint16(nativeCommentLimit) // every source index fits in 16 bits
	type run struct{ lo, hi int }
	var runs [4]run
	used, start := 0, 0
	for i := 1; i < len(rows); i++ {
		if rows[i-1].VposMs <= rows[i].VposMs {
			continue
		}
		if used == len(runs)-1 {
			// More runs or arbitrary order: include the original index in
			// each key to break ties without moving rows during the sort.
			keys := make([]uint64, len(rows))
			for j := range rows {
				keys[j] = uint64(rows[j].VposMs)<<16 | uint64(j)
			}
			slices.Sort(keys)
			permuteCommentRows(rows, keys)
			return
		}
		runs[used] = run{start, i}
		used++
		start = i
	}
	if used == 0 {
		return
	}
	runs[used] = run{start, len(rows)}
	used++
	order := make([]uint16, len(rows))
	for i := range rows {
		// On a tie the earlier run wins, preserving response order.
		best := 0
		for j := 1; j < used; j++ {
			if rows[runs[j].lo].VposMs < rows[runs[best].lo].VposMs {
				best = j
			}
		}
		r := &runs[best]
		order[i] = uint16(r.lo)
		r.lo++
		if r.lo == r.hi {
			copy(runs[best:], runs[best+1:used])
			used--
		}
	}
	permuteCommentRows(rows, order)
}

// The low 16 bits of each key hold the source index. Apply the
// permutation in cycles, moving each pointer-rich row at most once.
func permuteCommentRows[K uint64 | uint16](rows []timedComment, order []K) {
	for start, key := range order {
		src := int(uint16(key))
		if src == start {
			continue
		}
		saved := rows[start]
		dst := start
		for src != start {
			rows[dst] = rows[src]
			order[dst] = K(dst) // mark the destination as filled
			dst = src
			src = int(uint16(order[dst]))
		}
		rows[dst] = saved
		order[dst] = K(dst)
	}
}
