package main

import (
	"slices"
	"testing"
)

func TestNativeCueStorageDoesNotRetainFilteredTailsOrPriorVideo(t *testing.T) {
	first, second, third := commentAuthor{ID: "1"}, commentAuthor{ID: "2"}, commentAuthor{ID: "3"}
	rows := []timedComment{
		{Body: "First", VposMs: 1000, author: first},
		{Body: "Second", VposMs: 2000, author: second},
		{Body: "Third", VposMs: 3000, author: third},
	}
	stream, err := testNativePlaybackStream()
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	n := &nativePlayer{stream: stream, allComments: rows, allCues: makeDanmakuCues(rows)}
	original := slices.Clone(n.allCues)
	n.applyCommentNG(map[commentAuthor]bool{first: true})
	previous := n.filteredCues
	n.applyCommentNG(map[commentAuthor]bool{first: true, third: true})
	if !slices.Equal(n.commentRows, []int{1}) || !slices.Equal(n.comments, original[1:2]) ||
		!slices.Equal(n.allCues, original) || previous[1] != (danmakuCue{}) {
		t.Fatal("NG changed the source or retained the removed row beyond the filtered slice")
	}

	nextRows := []timedComment{{Body: "Next video", author: third}}
	n.stagedComments = &nativeCommentData{rows: nextRows, cues: makeDanmakuCues(nextRows)}
	n.installComments(map[commentAuthor]bool{first: true})
	if len(n.comments) != 1 || n.comments[0].body != "Next video" || &n.comments[0] == &previous[0] {
		t.Fatal("new comment metadata reused the previous video's filtered buffer")
	}
	n.applyCommentNG(nil)
	if &n.comments[0] != &n.allCues[0] || n.filteredCues != nil {
		t.Fatal("removing the filter did not release the separate cue array")
	}
}

func TestUnrelatedNGEntrySharesOnlyUnfilteredCues(t *testing.T) {
	rows := []timedComment{{Body: "one", author: commentAuthor{ID: "1"}}, {Body: "two", author: commentAuthor{ID: "2"}}}
	n := nativePlayer{allComments: rows, allCues: makeDanmakuCues(rows)}
	n.applyCommentNG(map[commentAuthor]bool{{ID: "9"}: true})
	if len(n.comments) != 2 || &n.comments[0] != &n.allCues[0] {
		t.Fatal("copied unfiltered cues")
	}
	n.applyCommentNG(map[commentAuthor]bool{{ID: "1"}: true})
	if len(n.comments) != 1 || n.comments[0].body != "two" || n.allCues[0].body != "one" {
		t.Fatal("filter changed shared cues")
	}
}

func TestNGKeepsUnblockedRunsInSourceOrder(t *testing.T) {
	a, b, c := commentAuthor{ID: "11"}, commentAuthor{ID: "22"}, commentAuthor{ID: "33"}
	var rows []timedComment
	for i, user := range []commentAuthor{a, b, b, c, c, a, c, b, a} {
		row := timedComment{Body: user.ID, VposMs: int64(i * 200), author: user}
		if i%3 == 0 {
			row.Commands = []string{"ue"}
		}
		rows = append(rows, row)
	}
	n := &nativePlayer{allComments: rows, allCues: makeDanmakuCues(rows)}
	original := slices.Clone(n.allCues)
	for _, blocked := range []map[commentAuthor]bool{
		{a: true}, {b: true}, {b: false}, {b: true, c: true}, {a: true, b: true, c: true}, {a: true, b: false}, nil,
	} {
		n.applyCommentNG(blocked)
		var indices []int
		var cues []danmakuCue
		for i, row := range rows {
			if !blocked[row.author] {
				indices = append(indices, i)
			}
		}
		for _, cue := range original {
			if !blocked[cue.author] {
				cues = append(cues, cue)
			}
		}
		if !slices.Equal(indices, n.commentRows) || !slices.Equal(cues, n.comments) || !slices.Equal(n.allCues, original) {
			t.Fatal("NG changed an unblocked cue or row", blocked)
		}
	}
}
