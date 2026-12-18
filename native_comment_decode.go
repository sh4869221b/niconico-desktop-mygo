package main

import (
	"bytes"
	"io"

	"github.com/sh4869221b/niconico-mygo-shared/comment"
)

const nativeCommentLimit = comment.Limit

func decodeNativeCommentRows(data []byte, videoID string) ([]timedComment, error) {
	return commentBlocks{data}.decode(videoID)
}

// All bytes of one bounded response, kept until decoding succeeds.
type commentBlocks [][]byte

func (parts commentBlocks) decode(videoID string) ([]timedComment, error) {
	rows, err := streamCommentRows(parts, videoID)
	if err != comment.ErrRepeatedArray {
		return rows, err
	}
	// encoding/json can merge repeated slices into their old elements,
	// including rows already filtered out. Replay that uncommon shape.
	if len(parts) == 1 {
		return bulkCommentRows(parts[0], videoID)
	}
	return bulkCommentRows(bytes.Join(parts, nil), videoID)
}

func readCommentBlocks(r io.Reader, length int64) (commentBlocks, error) {
	parts, err := comment.ReadBlocks(r, length)
	if err != nil {
		return nil, errStreamRead
	}
	return parts, nil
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
	row.Body = comment.Normalize(row.Body, row.VposMs)
	if row.Body == "" {
		return rows
	}
	if len(row.UserID) != 0 {
		row.author = authorForComment(videoID, row.UserID, row.Commands)
		row.UserID = nil
	}
	return append(rows, row)
}

func sortCommentRows(rows []timedComment) {
	comment.Sort(rows, func(row *timedComment) int64 { return row.VposMs })
}
