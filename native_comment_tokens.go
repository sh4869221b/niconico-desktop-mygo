package main

import (
	"bytes"
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"strconv"
	"strings"
)

// Leave the envelope and thread metadata to encoding/json. Their two arrays
// share a retention budget, even when a thread has many filtered rows.
func streamCommentRows(data []byte, videoID string) ([]timedComment, error) {
	var envelope streamEnvelope[struct{ Threads commentThreads }]
	threads := &envelope.Data.Threads
	threads.videoID = videoID
	// A brace count is only a capacity hint. Bound it for deeply nested
	// metadata and strings containing braces. The decoder enforces the cap.
	hint := min(nativeCommentLimit, len(data)/32, bytes.Count(data, []byte("}")))
	threads.rows = make([]timedComment, 0, hint)
	// We discard the entire result on error. Validate as we consume it
	// instead of pre-scanning the document and each nested array solely
	// to report a v1 syntax error before any type error.
	if err := jsonv2.Unmarshal(data, &envelope, json.DefaultOptionsV1(), json.ReportErrorsWithLegacySemantics(false)); err != nil {
		if errors.Is(err, errRepeatedCommentArray) {
			return nil, errRepeatedCommentArray
		}
		return nil, errInvalidStreamJSON
	}
	if _, err := envelope.result(false); err != nil {
		return nil, err
	}
	return threads.rows, nil
}

type commentThreads struct {
	videoID string
	rows    []timedComment
	seen    bool
}

type boundedThreadRows struct {
	parent *commentThreads
	seen   bool
}

// Repeated slices can merge with prior elements under v1 rules. Hand that
// uncommon case back to the ordinary decoder with the original document.
func commentArray(d *jsontext.Decoder, seen *bool, read func() error) error {
	if *seen {
		return errRepeatedCommentArray
	}
	*seen = true
	return commentContainer(d, '[', ']', read)
}

// null is accepted for all the destination structs and slices in the v1 schema.
func commentContainer(d *jsontext.Decoder, open, close jsontext.Kind, read func() error) error {
	switch d.PeekKind() {
	case 'n':
		return d.SkipValue()
	case open:
		if _, err := d.ReadToken(); err != nil {
			return err
		}
	default:
		return errInvalidStreamJSON
	}
	for d.PeekKind() != close {
		if err := read(); err != nil {
			return err
		}
	}
	_, err := d.ReadToken()
	return err
}

func (threads *commentThreads) UnmarshalJSONFrom(d *jsontext.Decoder) error {
	var thread struct{ Comments boundedThreadRows }
	return commentArray(d, &threads.seen, func() error {
		thread.Comments = boundedThreadRows{parent: threads}
		return jsonv2.UnmarshalDecode(d, &thread)
	})
}

func (comments *boundedThreadRows) UnmarshalJSONFrom(d *jsontext.Decoder) error {
	parent := comments.parent
	var row timedComment
	return commentArray(d, &comments.seen, func() error {
		keep := len(parent.rows) < nativeCommentLimit
		row = timedComment{}
		if err := readCommentRow(d, &row, keep, parent.videoID); err != nil {
			return err
		}
		if keep {
			parent.rows = appendNativeComment(parent.rows, row, parent.videoID)
		}
		return nil
	})
}

func readCommentRow(d *jsontext.Decoder, row *timedComment, keep bool, videoID string) error {
	var authorID string
	err := commentContainer(d, '{', '}', func() error {
		t, err := d.ReadToken()
		if err != nil || t.Kind() != '"' {
			return errInvalidStreamJSON
		}
		switch commentField(t.String()) {
		case "body":
			switch d.PeekKind() {
			case 'n':
				err = d.SkipValue()
			case '"':
				if keep {
					t, err = d.ReadToken()
					if err == nil {
						row.Body = t.String()
					}
				} else {
					err = d.SkipValue()
				}
			default:
				return errInvalidStreamJSON
			}
		case "vposMs":
			if d.PeekKind() == 'n' {
				err = d.SkipValue()
			} else {
				if d.PeekKind() != '0' {
					return errInvalidStreamJSON
				}
				v, e := d.ReadValue()
				if e != nil {
					return e
				}
				row.VposMs, err = strconv.ParseInt(string(v), 10, 64)
			}
		case "commands":
			if keep {
				err = jsonv2.UnmarshalDecode(d, &row.Commands)
			} else {
				err = skipCommentCommands(d)
			}
		case "userId":
			// Unlike body, userId accepts any JSON: only a string identifies an author.
			authorID = ""
			if keep && d.PeekKind() == '"' {
				t, err = d.ReadToken()
				if err == nil {
					authorID = t.String()
				}
			} else {
				err = d.SkipValue()
			}
		default:
			err = d.SkipValue()
		}
		return err
	})
	if err == nil && authorID != "" {
		row.author = commentAuthorForID(videoID, authorID, row.Commands)
	}
	return err
}

func skipCommentCommands(d *jsontext.Decoder) error {
	return commentContainer(d, '[', ']', func() error {
		if k := d.PeekKind(); k != '"' && k != 'n' {
			return errInvalidStreamJSON
		}
		return d.SkipValue()
	})
}

// Match the ordinary decoder's case-insensitive field names; unknown fields are skipped.
func commentField(key string) string {
	switch key {
	case "body", "vposMs", "commands", "userId":
		return key
	}
	for _, name := range [...]string{"body", "vposMs", "commands", "userId"} {
		if strings.EqualFold(key, name) {
			return name
		}
	}
	return ""
}
