package main

import (
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"

	"github.com/sh4869221b/niconico-mygo-shared/comment"
)

// Leave the envelope and thread metadata to encoding/json. Their two arrays
// share a retention budget, even when a thread has many filtered rows.
func streamCommentRows(parts commentBlocks, videoID string) ([]timedComment, error) {
	var envelope streamEnvelope[struct{ Threads commentThreads }]
	threads := &envelope.Data.Threads
	threads.scope = scopeForVideo(videoID)
	threads.decoder.Mode = comment.Compatible
	threads.rows = make([]timedComment, 0, comment.Hint(parts))
	err := comment.Unmarshal(parts, &envelope, json.DefaultOptionsV1(), json.ReportErrorsWithLegacySemantics(false))
	if err != nil {
		if errors.Is(err, comment.ErrRepeatedArray) {
			return nil, comment.ErrRepeatedArray
		}
		return nil, errInvalidStreamJSON
	}
	if _, err := envelope.result(false); err != nil {
		return nil, err
	}
	return threads.rows, nil
}

type commentThreads struct {
	scope   commentScope
	decoder comment.Decoder
	rows    []timedComment
	seen    bool
}

type boundedThreadRows struct {
	parent *commentThreads
	seen   bool
}

func (threads *commentThreads) UnmarshalJSONFrom(d *jsontext.Decoder) error {
	var thread struct{ Comments boundedThreadRows }
	return comment.ReadArray(d, &threads.seen, comment.Compatible, func() error {
		thread.Comments = boundedThreadRows{parent: threads}
		return jsonv2.UnmarshalDecode(d, &thread)
	})
}

func (comments *boundedThreadRows) UnmarshalJSONFrom(d *jsontext.Decoder) error {
	parent := comments.parent
	var row timedComment
	return comment.ReadArray(d, &comments.seen, comment.Compatible, func() error {
		keep := len(parent.rows) < nativeCommentLimit
		row = timedComment{}
		if err := parent.readCommentRow(d, &row, keep); err != nil {
			return err
		}
		if keep {
			parent.rows = appendNativeComment(parent.rows, row, string(parent.scope))
		}
		return nil
	})
}

func (threads *commentThreads) readCommentRow(d *jsontext.Decoder, row *timedComment, keep bool) error {
	decoded, err := threads.decoder.ReadRow(d, keep)
	if err != nil {
		return err
	}
	*row = timedComment{Body: decoded.Body, VposMs: decoded.VposMs, Commands: decoded.Commands}
	if decoded.UserID != "" {
		row.author = threads.scope.author(decoded.UserID, decoded.Commands)
	}
	return nil
}
