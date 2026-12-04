package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"strconv"
	"strings"

	"github.com/sh4869221b/niconico-desktop-mygo/internal/commenttext"
)

const nativeCommentLimit = 15000
const chunkedCommentThreshold = 3 << 19

var errRepeatedCommentArray = errors.New("repeated comment array")

func decodeNativeCommentRows(data []byte, videoID string) ([]timedComment, error) {
	// Every retained row is a JSON object. A successful response also
	// has the envelope, meta, data and at least one thread object. Other
	// closing braces only raise this upper bound, so long comments
	// alone do not require chunked decoding.
	if len(data) >= chunkedCommentThreshold && bytes.Count(data, []byte("}")) > nativeCommentLimit+4 {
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
		comments := nativeCommentRows{remaining: nativeCommentLimit - len(t.rows), videoID: t.videoID}
		if err := visitCommentElements(item, '{', '}', 1, func(member []byte) error {
			name, value := commentObjectMember(member)
			if !bytes.EqualFold(name, []byte("comments")) {
				return nil
			}
			return comments.UnmarshalJSON(value)
		}); err != nil {
			return err
		}
		if len(t.rows) == 0 {
			t.rows = comments.rows
		} else {
			t.rows = append(t.rows, comments.rows...)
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

// commentObjectMember is called only for objects from syntax-validated
// JSON. A literal colon inside a quoted key means the key cannot match
// any of the known fields. Decode escaped names exactly as encoding/json.
func commentObjectMember(member []byte) ([]byte, []byte) {
	name, value, _ := bytes.Cut(member, []byte(":"))
	name = bytes.TrimSpace(name)
	if len(name) < 2 || name[len(name)-1] != '"' {
		return nil, nil
	}
	if bytes.ContainsRune(name, '\\') {
		var field string
		_ = json.Unmarshal(name, &field)
		return []byte(field), bytes.TrimSpace(value)
	}
	return name[1 : len(name)-1], bytes.TrimSpace(value)
}

// Syntax has already been validated by the envelope decoder. After the
// display limit, check only known field types without copying the tail or
// decoding any of its already-validated strings.
func validateDiscardedComments(data []byte) error {
	return visitCommentElementGroups(data, 1, func(item []byte) error {
		return visitCommentElements(item, '{', '}', 1, func(member []byte) error {
			name, value := commentObjectMember(member)
			if bytes.Equal(value, []byte("null")) {
				return nil
			}
			switch {
			case bytes.EqualFold(name, []byte("body")):
				return validateDiscardedCommentString(value)
			case bytes.EqualFold(name, []byte("vposMs")):
				if _, err := strconv.ParseInt(string(value), 10, 64); err != nil {
					return errInvalidStreamJSON
				}
			case bytes.EqualFold(name, []byte("commands")):
				return visitCommentArray(value, 1, validateDiscardedCommentString)
			}
			return nil
		})
	})
}

func validateDiscardedCommentString(raw []byte) error {
	raw = bytes.TrimSpace(raw)
	if raw[0] == '"' || bytes.Equal(raw, []byte("null")) {
		return nil
	}
	return errInvalidStreamJSON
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
		if len(r.rows) == r.remaining {
			return validateDiscardedComments(items)
		}
		// Retained rows go through the usual typed decoder.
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
	return visitCommentElements(data, '[', ']', groupSize, visit)
}

func visitCommentElements(data []byte, opener, closer byte, groupSize int, visit func([]byte) error) error {
	data = bytes.TrimSpace(data)
	if bytes.Equal(data, []byte("null")) {
		return nil
	}
	if len(data) < 2 || data[0] != opener || data[len(data)-1] != closer {
		return errors.New("invalid comment container")
	}
	return visitCommentElementGroups(data[1:len(data)-1], groupSize, visit)
}

func visitCommentElementGroups(data []byte, groupSize int, visit func([]byte) error) error {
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
