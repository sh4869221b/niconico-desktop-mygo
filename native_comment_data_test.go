package main

import (
	"errors"
	"slices"
	"testing"

	"github.com/sh4869221b/niconico-mygo-shared/danmaku"
)

func TestNativeCommentSelectionUsesSourceRows(t *testing.T) {
	blocked := commentAuthor{ID: "anon", Video: "sm9"}
	other := commentAuthor{ID: "anon", Video: "sm10"}
	source := nativeCommentData{rows: make([]timedComment, 66)}
	source.rows[0].author, source.rows[64].author, source.rows[65].author = blocked, blocked, other
	source.cues = []danmaku.Cue{{Row: 64}, {Row: 1}, {Row: 0}, {Row: 65}}
	initial := slices.Clone(source.cues)
	all := source.visible(nil, nil, nil)
	if len(all.rows) != 66 || &all.cues[0] != &source.cues[0] || all.buffer != nil {
		t.Fatal("unfiltered result must use immutable source")
	}
	first := source.visible(map[commentAuthor]bool{blocked: true}, all.rows, all.buffer)
	if len(first.rows) != 64 || first.rows[0] != 1 || first.rows[63] != 65 || !slices.Equal(first.cues, []danmaku.Cue{{Row: 1}, {Row: 65}}) {
		t.Fatalf("filtered list %v, cues %v", first.rows, first.cues)
	}
	next := source.visible(map[commentAuthor]bool{blocked: true, other: true}, first.rows, first.buffer)
	if len(next.rows) != 63 || len(next.cues) != 1 || next.cues[0].Row != 1 || !slices.Equal(source.cues, initial) {
		t.Fatal("second edit damaged the source or cue order")
	}
	restored := source.visible(map[commentAuthor]bool{blocked: false}, next.rows, next.buffer)
	if len(restored.rows) != 66 || !slices.Equal(restored.cues, initial) || restored.buffer != nil {
		t.Fatal("failed to restore original rows")
	}
}

func TestNativeCommentsPrepareStyleBeforeDroppingCommands(t *testing.T) {
	prepared := prepareNativeComments([]timedComment{{Body: "fixture", VposMs: 1100, Commands: []string{"ue", "red"}}}, nil)
	if len(prepared.cues) != 1 || prepared.cues[0].Style.Position != danmaku.Top || prepared.cues[0].Style.RGB != 0xff0000 || prepared.rows[0].Commands != nil {
		t.Fatal("lost commands before preparing the overlay or retained them afterwards")
	}
	if prepareNativeComments(nil, nil).notice == prepareNativeComments(nil, errors.New("fixture")).notice {
		t.Fatal("empty and failed responses are indistinguishable")
	}
}
