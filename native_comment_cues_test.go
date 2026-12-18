package main

import (
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/sh4869221b/niconico-mygo-shared/danmaku"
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
		!slices.Equal(n.allCues, original) || previous[1] != (danmaku.Cue{}) {
		t.Fatal("NG changed the source or retained the removed row beyond the filtered slice")
	}

	nextRows := []timedComment{{Body: "Next video", author: third}}
	n.stagedComments = &nativeCommentData{rows: nextRows, cues: makeDanmakuCues(nextRows)}
	n.installComments(map[commentAuthor]bool{first: true})
	if len(n.comments) != 1 || n.comments[0].Body != "Next video" || &n.comments[0] == &previous[0] {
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
	if len(n.comments) != 1 || n.comments[0].Body != "two" || n.allCues[0].Body != "one" {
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
		var cues []danmaku.Cue
		for i, row := range rows {
			if !blocked[row.author] {
				indices = append(indices, i)
			}
		}
		for _, cue := range original {
			if !blocked[commentAuthor{ID: cue.Body}] {
				cues = append(cues, cue)
			}
		}
		if !slices.Equal(indices, n.commentRows) || !slices.Equal(cues, n.comments) || !slices.Equal(n.allCues, original) {
			t.Fatal("NG changed an unblocked cue or row", blocked)
		}
	}
}

func TestNGMatchesFilteringBeforeCueOrderingAtLimit(t *testing.T) {
	blocked := commentAuthor{ID: "nvc:123456789012345678901234567", Video: "sm9"}
	allowed := commentAuthor{ID: blocked.ID, Video: "sm8"}
	rows := make([]timedComment, nativeCommentLimit)
	var visible []timedComment
	var indices []int
	for i := range rows {
		c := &rows[i]
		c.Body, c.VposMs = strconv.Itoa(i), int64(i/3)*10
		if i%5 == 0 {
			c.Commands = []string{"ue"}
		}
		if i%29 == 0 {
			// Visible in the list, blank inside the shorter overlay limit.
			c.Body = strings.Repeat(" ", 240) + c.Body
		}
		if i%64 == 0 || i%64 == 63 || i == len(rows)-1 {
			c.author = blocked
		} else {
			c.author = allowed
			visible = append(visible, *c)
			indices = append(indices, i)
		}
	}
	n := &nativePlayer{allComments: rows, allCues: makeDanmakuCues(rows)}
	n.applyCommentNG(map[commentAuthor]bool{blocked: true})
	want := makeDanmakuCues(visible)
	for i := range want {
		want[i].Row = uint16(indices[want[i].Row])
	}
	if !slices.Equal(n.commentRows, indices) || !slices.Equal(n.comments, want) {
		t.Fatal("NG changed the order or scope of surviving comments")
	}
}
