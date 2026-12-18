package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestLargeCommentDecodeKeepsOnlyTheFirstValidRowsInThreadOrder(t *testing.T) {
	first := repeatedCommentJSON(7_500, "first", 2000)
	second := repeatedCommentJSON(7_505, "second", 1000)
	threads := `[{"comments":[null,{"body":"", "vposMs":0},` + first + `]},null,{"comments":[{"body":"bad position","vposMs":-1},` + second + `]}]`
	large := largeCommentResponse(threads, 200)
	got, err := decodeNativeCommentRows(large, "sm9")
	if err != nil || len(got) != nativeCommentLimit {
		t.Fatalf("bounded decode got %d comments, error %v", len(got), err)
	}
	body, err := decodeStreamJSON[struct {
		Threads []struct{ Comments []timedComment }
	}](large, false)
	if err != nil {
		t.Fatal(err)
	}
	var want []timedComment
	for _, thread := range body.Threads {
		for _, row := range thread.Comments {
			if len(want) < nativeCommentLimit {
				want = appendNativeComment(want, row, "sm9")
			}
		}
	}
	if !reflect.DeepEqual(got, want) || !strings.HasSuffix(got[nativeCommentLimit-1].Body, "7499") {
		t.Fatal("bounded decoder changed the selected rows, ordering or text")
	}
}

func TestLargeCommentDecodeValidatesTheWholeResponse(t *testing.T) {
	full := repeatedCommentJSON(nativeCommentLimit, "row", 2000)
	for _, tc := range []struct {
		name   string
		tail   string
		status int
	}{
		{name: "wrong body type beyond cap", tail: `,{"body":12}`, status: 200},
		{name: "wrong time type beyond cap", tail: `,{"vposMs":true}`, status: 200},
		{name: "wrong command type beyond cap", tail: `,{"commands":[null,42]}`, status: 200},
		{name: "malformed tail beyond cap", tail: `,{"body":"unfinished}`, status: 200},
		{name: "failure status after data", status: 503},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := largeCommentResponse(`[{"comments":[`+full+tc.tail+`]}]`, tc.status)
			got, err := decodeNativeCommentRows(data, "sm9")
			if err != errInvalidStreamJSON || got != nil {
				t.Fatalf("invalid response returned %d partial rows, error %v", len(got), err)
			}
		})
	}
}

func TestLargeCommentDecodePreservesOrdinaryRepeatedArraySemantics(t *testing.T) {
	primary := `[{"comments":[{"body":"retained","vposMs":3}],"COMMENTS":[{"vposMs":7}]}]`
	data := largeCommentResponse(primary, 200)
	rows, err := decodeNativeCommentRows(data, "sm9")
	if err != nil || len(rows) != 1 || rows[0].Body != "retained" || rows[0].VposMs != 7 {
		t.Fatalf("repeated array did not use standard JSON semantics: %+v, %v", rows, err)
	}
}

func TestLargeCommentDecodeAcceptsEscapedCommentFieldAndNestedUnknownValues(t *testing.T) {
	data := largeCommentResponse(`[{"un:known":[{"comments":0}],"\u0063OMMENTS":[{"body":"kept","vposMs":2}],"other":{"comments":"ignored"}}]`, 200)
	rows, err := decodeNativeCommentRows(data, "sm9")
	if err != nil || len(rows) != 1 || rows[0].Body != "kept" || rows[0].VposMs != 2 {
		t.Fatalf("escaped key or surrounding data changed decoding: %+v, %v", rows, err)
	}
}

func TestStreamCommentRowsPreservesDocumentDepth(t *testing.T) {
	for _, levels := range []int{9993, 9994, 9995, 10000} {
		t.Run(fmt.Sprint(levels), func(t *testing.T) {
			value := strings.Repeat("[", levels) + "0" + strings.Repeat("]", levels)
			data := largeCommentResponse(`[{"comments":[{"body":"kept","unknown":`+value+`}]}]`, 200)
			want, wantErr := bulkCommentRows(data, "sm9")
			got, gotErr := decodeNativeCommentRows(data, "sm9")
			if !errors.Is(gotErr, wantErr) || !reflect.DeepEqual(got, want) {
				t.Fatalf("whole-document depth parity: bulk=%v streamed=%v", wantErr, gotErr)
			}
		})
	}
}

func FuzzStreamCommentRows(f *testing.F) {
	for _, seed := range []string{
		`{"meta":{"status":200},"data":{"threads":[{"comments":[{"body":"a","vposMs":2,"commands":["red",null],"userId":"42"}]}]}}`,
		`{"meta":{"status":200},"data":{"threads":[null,{},{"comments":null}]},"ignored":{"nested":[{}]}}`,
		`{"data":{"threads":[{"comments":[{"body":"one","commands":["red"]}],"COMMENTS":[{"vposMs":3,"commands":[null]}]}]},"meta":{"status":200}}`,
		`{"data":{"threads":[{"comments":[{"body":"one","commands":["red"],"commands":[null],"BODY":null}]}]},"meta":{"status":200}}`,
		`{"meta":{"status":200},"data":{"threads":[{"comments":[{"body":"one"}]}]},"DATA":{"threads":[{"comments":[{"vposMs":4}]}]}}`,
		`{"meta":{"status":200},"data":{"threads":[{"c\u006fmments":[{"body":"escaped \"key\"","userId":false}]}]}}`,
		`{"data":{"threads":[{"comments":[{"body":1,"body":"valid later"}]}]},"meta":{"status":200}}`,
		`{"meta":{"status":200},"data":{"threads":[{"comments":[{"body":"old"}],"comments":null}]}}`,
		`{"meta":{"status":200},"data":{"threads":[{"comments":[{"body":"old"}]}]},"DATA":{"THREADS":null}}`,
		`{"meta":{"status":200},"data":{"threads":null},"DATA":{"threads":[{"comments":[{"body":"new"}]}]}}`,
		`{"meta":{"status":200},"data":{"threads":[{"comments":[{"body":"old"}]}]},"DATA":null}`,
		`{"meta":{"status":503},"data":{}}`, `{"meta":{"status":200}} {}`, `{"meta":{"status":200},}`,
	} {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		want, wantErr := bulkCommentRows(data, "sm9")
		mid := len(data) / 2
		for _, parts := range []commentBlocks{{data}, {data[:mid], data[mid:]}} {
			got, gotErr := parts.decode("sm9")
			if !errors.Is(gotErr, wantErr) || !reflect.DeepEqual(got, want) {
				t.Fatalf("bulk %v (%d rows), %d blocks %v (%d rows)", wantErr, len(want), len(parts), gotErr, len(got))
			}
		}
	})
}

func TestNativeCommentRequestCapsBeforeStableSortAndNG(t *testing.T) {
	const scopedID = "nvc:ABCDEFGHIJKLMNOPQRSTUVWXYZ_"
	prefix := `{"body":" ","vposMs":0},{"body":"negative","vposMs":-1},{"body":"blocked","vposMs":7,"userId":"` + scopedID + `","commands":["184"]},{"body":"first tie","vposMs":7},`
	threads := `[{"comments":[` + prefix + repeatedCommentJSON(nativeCommentLimit-4, "middle", 2000) + `]},` +
		`{"comments":[{"body":"second tie","vposMs":7},{"body":"last","vposMs":86400000},{"body":"past the cap","vposMs":0}]}]`
	data := string(largeCommentResponse(threads, 200))
	data += strings.Repeat(" ", (8<<20)-len(data)) // the size limit itself is accepted
	var w watchData
	w.Video.ID = "sm9"
	w.Comment.NVComment.Server = "https://nvcomment.nicovideo.jp"
	w.Comment.NVComment.ThreadKey = "fixture"
	w.Comment.NVComment.Params = []byte(`{}`)
	previous := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = previous })
	requests := 0
	http.DefaultTransport = requestFunc(func(*http.Request) (*http.Response, error) { requests++; return testResponse(200, data), nil })
	rows, err := nativeComments(t.Context(), w)
	if err != nil || requests != 1 || len(rows) != nativeCommentLimit {
		t.Fatalf("requests=%d rows=%d err=%v", requests, len(rows), err)
	}
	blocked := commentAuthor{ID: scopedID, Video: "sm9"}
	if rows[0].Body != "blocked" || rows[0].author != blocked || rows[1].Body != "first tie" || rows[2].Body != "second tie" || rows[len(rows)-1].Body != "last" {
		t.Fatal("source cap, stable ties or per-video author changed")
	}
	n := &nativePlayer{allComments: rows, allCues: makeDanmakuCues(rows)}
	n.applyCommentNG(map[commentAuthor]bool{blocked: true})
	if len(n.commentRows) != nativeCommentLimit-1 || len(n.comments) != nativeCommentLimit-1 || n.commentRows[0] != 1 || n.comments[0].Body != "first tie" {
		t.Fatal("list and overlay did not apply the same scoped NG entry after the cap")
	}
}

func TestNativeCommentRequestKeepsSizeBoundAndHonorsCancellation(t *testing.T) {
	var watch watchData
	watch.Comment.NVComment.Server = "https://nvcomment.nicovideo.jp"
	watch.Comment.NVComment.ThreadKey = "fixture"
	watch.Comment.NVComment.Params = []byte(`{}`)
	previous := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = previous })
	http.DefaultTransport = requestFunc(func(req *http.Request) (*http.Response, error) {
		return testResponse(200, strings.Repeat(" ", 8<<20+1)), nil
	})
	if rows, err := nativeComments(t.Context(), watch); rows != nil || err == nil || err.Error() != "再生情報を読み取れませんでした" {
		t.Fatalf("oversized response returned rows or wrong error: %d, %v", len(rows), err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	http.DefaultTransport = requestFunc(func(req *http.Request) (*http.Response, error) {
		cancel()
		return testResponse(200, `{"meta":{"status":200},"data":{"threads":[{"comments":[{"body":"late","vposMs":10}]}]}}`), nil
	})
	if rows, err := nativeComments(ctx, watch); rows != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled response returned rows or wrong error: %d, %v", len(rows), err)
	}
}

func repeatedCommentJSON(n int, name string, at int) string {
	var json strings.Builder
	for i := range n {
		if i != 0 {
			json.WriteByte(',')
		}
		fmt.Fprintf(&json, `{"body":"%s delimiter }], \"quoted\" %d","vposMs":%d,"commands":["ue","red"],"userId":"1"}`, name, i, at)
	}
	return json.String()
}

func largeCommentResponse(threads string, status int) []byte {
	const largeCommentResponseBytes = 3 << 19
	return []byte(fmt.Sprintf(`{"data":{"threads":%s},"padding":"%s","meta":{"status":%d}}`, threads, strings.Repeat("}", largeCommentResponseBytes), status))
}

func TestSortCommentRowsStable(t *testing.T) {
	for _, count := range []int{0, 1, 2, 37, 1200, nativeCommentLimit} {
		for _, kind := range []string{"sorted", "reversed", "mixed"} {
			rows := make([]timedComment, count)
			for i := range rows {
				ms := i / 7
				switch kind {
				case "reversed":
					ms = (count - i) / 7
				case "mixed":
					ms = (i * 7919) % 517
				}
				if i == count/2 && kind == "mixed" {
					ms = 86400000
				}
				rows[i] = timedComment{Body: fmt.Sprint(i), VposMs: int64(ms), Commands: []string{"ue", "big"}}
			}
			want := slices.Clone(rows)
			slices.SortStableFunc(want, func(a, b timedComment) int { return cmp.Compare(a.VposMs, b.VposMs) })
			sortCommentRows(rows)
			if !reflect.DeepEqual(rows, want) {
				t.Fatalf("order changed for %s, n=%d", kind, count)
			}
		}
	}
}

func TestSortCommentRowRuns(t *testing.T) {
	// Uneven lengths exercise removal of the first, middle and last
	// run. Duplicate positions straddle every thread boundary.
	for _, lengths := range [][]int{{8, 3}, {4, 2, 8}, {6, 8, 2, 4}, {10, 2, 6, 4, 8}} {
		var rows []timedComment
		for thread, size := range lengths {
			for i := range size {
				rows = append(rows, timedComment{Body: fmt.Sprintf("%d/%d", thread, i), VposMs: int64(i) * 1000})
			}
		}
		want := slices.Clone(rows)
		slices.SortStableFunc(want, func(a, b timedComment) int { return cmp.Compare(a.VposMs, b.VposMs) })
		sortCommentRows(rows)
		if !reflect.DeepEqual(rows, want) {
			t.Fatalf("unstable merge of runs %v", lengths)
		}
	}
}
