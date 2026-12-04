package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"

	"github.com/sh4869221b/niconico-desktop-mygo/internal/commenttext"
)

const nativeCommentLimit = 15000
const chunkedCommentThreshold = 3 << 19

var errRepeatedCommentArray = errors.New("repeated comment array")

func decodeNativeCommentRows(data []byte, videoID string) ([]timedComment, error) {
	if len(data) >= chunkedCommentThreshold {
		var response streamEnvelope[struct{ Threads nativeCommentThreads }]
		response.Data.Threads.videoID = videoID
		err := json.Unmarshal(data, &response)
		switch err {
		case nil:
			body, err := response.result(false)
			return body.Threads.rows, err
		case errRepeatedCommentArray:
			// Go's decoder can merge fields from a repeated slice. Keep
			// its ordinary behavior for ambiguous input.
		default:
			return nil, errInvalidStreamJSON
		}
	}
	response, err := decodeStreamJSON[struct {
		Threads []struct{ Comments []timedComment }
	}](data, false)
	if err != nil {
		return nil, err
	}
	rows := make([]timedComment, 0, 1024)
	for _, thread := range response.Threads {
		rows = appendNativeComments(rows, thread.Comments, nativeCommentLimit, videoID)
	}
	return rows, nil
}

func appendNativeComments(dst, rows []timedComment, limit int, videoID string) []timedComment {
	for _, comment := range rows {
		if len(dst) == limit {
			break
		}
		if comment.VposMs < 0 || comment.VposMs > 86_400_000 || strings.TrimSpace(comment.Body) == "" {
			continue
		}
		comment.Body = commenttext.List(comment.Body)
		if comment.Body != "" {
			comment.author = authorForComment(videoID, comment.UserID, comment.Commands)
			comment.UserID = nil
			dst = append(dst, comment)
		}
	}
	return dst
}

type nativeCommentThreads struct {
	videoID string
	rows    []timedComment
	seen    bool
}

func (t *nativeCommentThreads) UnmarshalJSON(data []byte) error {
	if t.seen {
		return errRepeatedCommentArray
	}
	t.seen = true
	return visitCommentArray(data, 1, func(item []byte) error {
		thread := struct{ Comments nativeCommentRows }{
			Comments: nativeCommentRows{remaining: nativeCommentLimit - len(t.rows), videoID: t.videoID},
		}
		if err := json.Unmarshal(item, &thread); err != nil {
			return err
		}
		if len(t.rows) == 0 {
			t.rows = thread.Comments.rows
		} else {
			t.rows = append(t.rows, thread.Comments.rows...)
		}
		return nil
	})
}

type nativeCommentRows struct {
	videoID   string
	remaining int
	rows      []timedComment
	seen      bool
}

func (r *nativeCommentRows) UnmarshalJSON(data []byte) error {
	const batchSize = 128
	var scratch []timedComment
	var batch []byte
	if r.seen {
		return errRepeatedCommentArray
	}
	r.seen = true
	return visitCommentArray(data, batchSize, func(items []byte) error {
		// Whole batches keep the ordinary typed decoder, including type
		// checks after the number of retained comments reaches its limit.
		batch = append(batch[:0], '[')
		batch = append(batch, items...)
		batch = append(batch, ']')
		clear(scratch)
		if err := json.Unmarshal(batch, &scratch); err != nil {
			return err
		}
		r.rows = appendNativeComments(r.rows, scratch, r.remaining, r.videoID)
		return nil
	})
}

// visitCommentArray divides an already syntax-validated JSON array into
// element groups without materializing a RawMessage for each element.
func visitCommentArray(data []byte, groupSize int, visit func([]byte) error) error {
	data = bytes.TrimSpace(data)
	if bytes.Equal(data, []byte("null")) {
		return nil
	}
	if len(data) < 2 || data[0] != '[' || data[len(data)-1] != ']' {
		return errors.New("expected a comments array")
	}
	data = data[1 : len(data)-1]
	start, depth, count := 0, 0, 0
	quoted := false
	for i := 0; i < len(data); i++ {
		ch := data[i]
		if quoted {
			if ch == '\\' {
				i++
			} else if ch == '"' {
				quoted = false
			}
			continue
		}
		switch ch {
		case '"':
			quoted = true
		case '{', '[':
			depth++
		case '}', ']':
			depth--
		case ',':
			if depth == 0 {
				count++
				if count == groupSize {
					if err := visit(data[start:i]); err != nil {
						return err
					}
					start, count = i+1, 0
				}
			}
		}
	}
	if len(bytes.TrimSpace(data[start:])) != 0 {
		return visit(data[start:])
	}
	return nil
}
