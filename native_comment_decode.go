package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"slices"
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

// The decoder checks JSON syntax before calling either of these methods.
type ignoredCommentField struct{}

func (*ignoredCommentField) UnmarshalJSON([]byte) error { return nil }

type discardedCommentString struct{}

func (*discardedCommentString) UnmarshalJSON(value []byte) error {
	if value[0] != '"' && !bytes.Equal(value, []byte("null")) {
		return errInvalidStreamJSON
	}
	return nil
}

type discardedComment struct {
	Body     discardedCommentString
	VposMs   int64
	Commands []discardedCommentString
}

type commentRowDecoder struct {
	*json.Decoder
	largeValue bool
}

func (d *commentRowDecoder) value(dst any) error {
	start := d.InputOffset()
	err := d.Decode(dst)
	// Token has consumed at most five enclosing delimiters. A value under
	// 16 KiB cannot reach encoding/json's 10,000-level nesting limit.
	// Larger values get the same whole-document check as bulk decoding.
	if d.InputOffset()-start >= 16<<10 {
		d.largeValue = true
	}
	return err
}

func streamCommentRows(data []byte, videoID string) ([]timedComment, error) {
	d := commentRowDecoder{Decoder: json.NewDecoder(bytes.NewReader(data))}
	var meta struct{ Status int }
	var seenThreads bool
	var ignored ignoredCommentField
	rows := make([]timedComment, 0, 1024)
	readThread := func() error {
		seen := false
		return d.fields(func(key string) error {
			if !strings.EqualFold(key, "comments") {
				return d.value(&ignored)
			}
			if seen {
				return errRepeatedCommentArray
			}
			seen = true
			var discard discardedComment
			var row timedComment
			return d.container('[', func() error {
				if len(rows) == nativeCommentLimit {
					return d.value(&discard)
				}
				row = timedComment{}
				if err := d.value(&row); err != nil {
					return err
				}
				if len(rows) == cap(rows) {
					rows = slices.Grow(rows, nativeCommentLimit-len(rows))
				}
				rows = appendNativeComment(rows, row, videoID)
				return nil
			})
		})
	}
	readData := func(key string) error {
		if !strings.EqualFold(key, "threads") {
			return d.value(&ignored)
		}
		if seenThreads {
			return errRepeatedCommentArray
		}
		seenThreads = true
		return d.container('[', readThread)
	}
	err := d.fields(func(key string) error {
		switch {
		case strings.EqualFold(key, "meta"):
			return d.value(&meta)
		case strings.EqualFold(key, "data"):
			return d.fields(readData)
		default:
			return d.value(&ignored)
		}
	})
	if err == errRepeatedCommentArray {
		return nil, err
	}
	if err != nil || d.Decode(&ignored) != io.EOF || meta.Status < 200 || meta.Status >= 300 || d.largeValue && !json.Valid(data) {
		return nil, errInvalidStreamJSON
	}
	return rows, nil
}

func (d *commentRowDecoder) fields(visit func(string) error) error {
	return d.container('{', func() error {
		t, err := d.Token()
		key, ok := t.(string)
		if err != nil || !ok {
			return errInvalidStreamJSON
		}
		return visit(key)
	})
}

func (d *commentRowDecoder) container(open json.Delim, visit func() error) error {
	token, err := d.Token()
	if err != nil || token != nil && token != open {
		return errInvalidStreamJSON
	}
	if token == nil {
		return nil
	}
	for d.More() {
		if err := visit(); err != nil {
			return err
		}
	}
	_, err = d.Token()
	return err
}
