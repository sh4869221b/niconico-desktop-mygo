package main

import (
	"encoding/json"
	"slices"

	"github.com/sh4869221b/niconico-mygo-shared/danmaku"
)

type timedComment struct {
	Body     string
	VposMs   int64
	Commands []string
	UserID   json.RawMessage
	author   commentAuthor
}

type nativeCommentData struct {
	rows   []timedComment
	cues   []danmaku.Cue
	notice string
}

// The worker owns these normalized rows. Build the cues before dropping
// commands, then hand the original list and the paint order to the UI together.
func prepareNativeComments(rows []timedComment, err error) *nativeCommentData {
	details := &nativeCommentData{rows: rows, cues: makeDanmakuCues(rows)}
	// The list only needs the text, time and resolved author from here on.
	for i := range rows {
		rows[i].Commands = nil
	}
	if err != nil {
		details.notice = "コメントを取得できませんでした。"
	} else if len(rows) == 0 {
		details.notice = "表示できる日本語コメントはありません。"
	} else if len(rows) == nativeCommentLimit {
		details.notice = "取得したコメントのうち15,000件まで表示しています。"
	}

	return details
}

type visibleComments struct {
	rows   []int         // list order, indexing the unfiltered response
	cues   []danmaku.Cue // paint order, possibly aliasing the immutable source
	buffer []danmaku.Cue // only this slice can be reused for the next edit
}

// visible uses the source row identity for both orders. Reuse caller-owned
// scratch across NG edits without touching the source or playback state.
func (data nativeCommentData) visible(blocked map[commentAuthor]bool, rows []int, buffer []danmaku.Cue) visibleComments {
	// A single NG entry can be compared directly.
	var single commentAuthor
	var enabled bool
	if len(blocked) == 1 {
		for author, on := range blocked {
			single, enabled = author, on
		}
	}
	isBlocked := func(a commentAuthor) bool {
		if len(blocked) == 1 {
			return enabled && a == single
		}
		return blocked[a]
	}
	// The list and the overlay have different orders. Mark the hidden
	// rows once so the overlay never hashes an author a second time.
	var hidden [(nativeCommentLimit + 63) / 64]uint64
	rows = slices.Grow(rows[:0], len(data.rows))
	if len(blocked) == 0 {
		rows = rows[:len(data.rows)]
		for i := range rows {
			rows[i] = i
		}
	} else {
		for i := range data.rows {
			if !isBlocked(data.rows[i].author) {
				rows = append(rows, i)
			} else {
				hidden[i/64] |= 1 << (i % 64)
			}
		}
	}
	// The overlay reads the source cues directly when nothing is blocked.
	// Only the separate buffer can be overwritten by a later NG edit.
	if len(rows) == len(data.rows) {
		return visibleComments{rows: rows, cues: data.cues}
	}
	filtered := slices.Grow(buffer[:0], len(rows))
	// Copy whole surviving runs between blocked authors.
	start := 0
	for i := range data.cues {
		if j := data.cues[i].Row; hidden[j/64]&(1<<(j%64)) != 0 {
			filtered = append(filtered, data.cues[start:i]...)
			start = i + 1
		}
	}
	filtered = append(filtered, data.cues[start:]...)
	if len(filtered) < len(buffer) {
		clear(buffer[len(filtered):])
	}
	return visibleComments{rows: rows, cues: filtered, buffer: filtered}
}
