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

// sortCommentRows orders retained comments by playback time, breaking ties
// in response order. Both the validated millisecond position (one day) and
// the source index (nativeCommentLimit) fit in 32 bits.
func sortCommentRows(rows []timedComment) {
	for i := 1; i < len(rows); i++ {
		if rows[i-1].VposMs <= rows[i].VposMs {
			continue
		}
		// Sort compact keys and move each pointer-rich row at most once.
		order := make([]uint64, len(rows))
		for i := range rows {
			order[i] = uint64(rows[i].VposMs)<<32 | uint64(i)
		}
		slices.Sort(order)
		for start, key := range order {
			src := int(uint32(key))
			if src == start {
				continue
			}
			saved := rows[start]
			dst := start
			for src != start {
				rows[dst] = rows[src]
				order[dst] = uint64(dst) // mark this destination as filled
				dst = src
				src = int(uint32(order[dst]))
			}
			rows[dst] = saved
			order[dst] = uint64(dst)
		}
		return
	}
}
