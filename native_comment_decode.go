package main

import (
	"bytes"
	"errors"
	"strings"

	"github.com/sh4869221b/niconico-desktop-mygo/internal/commenttext"
)

const nativeCommentLimit = 15000
const largeCommentResponseBytes = 3 << 19

var errRepeatedCommentArray = errors.New("repeated comment array")

func decodeNativeCommentRows(data []byte, videoID string) ([]timedComment, error) {
	// A response with any retained rows also has the envelope, meta, data
	// and at least one thread object. Braces inside strings or unrelated
	// values only raise the upper bound on the number of comment objects.
	if len(data) >= largeCommentResponseBytes && bytes.Count(data, []byte("}")) > nativeCommentLimit+4 {
		rows, err := streamCommentRows(data, videoID)
		if err != errRepeatedCommentArray {
			return rows, err
		}
		// encoding/json can merge repeated slices into their old elements,
		// including rows already filtered out. Replay that uncommon shape.
	}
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
