package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"reflect"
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
		want = appendNativeComments(want, thread.Comments, nativeCommentLimit, "sm9")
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

func TestDiscardedCommentTypesMatchOrdinaryDecoder(t *testing.T) {
	for _, row := range []string{
		`null`, `{}`, `{"body":null,"vposMs":null,"commands":[null,"x"],"userId":{"arbitrary":true}}`,
		`{"B\u006fDY":"escaped","vposMs":-9223372036854775808,"ignored":{"body":1}}`,
		`{"vposMs":9223372036854775808}`, `{"vposMs":1e1}`, `{"vposMs":1.0}`,
		`{"body":false,"BODY":"later"}`, `{"B\u006fDY":false}`, `{"commandS":{}}`,
		`{"commandS":[[null],"later"]}`, `{"un:known":[{"body":false}]}`,
		`[]`, `1`, `true`, `"string"`,
	} {
		var ordinary timedComment
		if err := json.Unmarshal([]byte(row), &ordinary); (err == nil) != (validateDiscardedComments([]byte(row)) == nil) {
			t.Errorf("type check differs from ordinary decoder for %s: %v", row, err)
		}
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
	// Closing braces in a quoted value also count in the cheap upper
	// bound, guaranteeing that these cases exercise the chunked decoder.
	return []byte(fmt.Sprintf(`{"data":{"threads":%s},"padding":"%s","meta":{"status":%d}}`, threads, strings.Repeat("}", chunkedCommentThreshold), status))
}
