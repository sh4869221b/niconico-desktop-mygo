package main

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"testing/iotest"
)

func TestCommentBlocksAcrossTokenBoundaries(t *testing.T) {
	for _, doc := range []string{
		`{"meta":{"status":200},"data":{"threads":[{"comments":[{"body":"日本語\n\u3042","vposMs":60504,"commands":["184","big","black"],"userId":"nvc:012345678901234567890123456"}]}]}}`,
		`{"meta":{"status":200},"data":{"threads":[{"comments":[{"body":"first","vposMs":30,"commands":["red","blue","big"]}],"COMMENTS":[{"commands":[null,"white"],"vposMs":20}]}]}}`,
		`{"meta":{"status":200},"data":{"threads":[{"comments":[{"body":"early"},{"body":20}]}]}}`,
		`{"meta":{"status":200},"data":{"threads":[]}} trailing`,
	} {
		data := []byte(doc)
		want, wantErr := bulkCommentRows(data, "sm9")
		for i := 0; i <= len(data); i++ {
			got, err := (commentBlocks{data[:i], data[i:]}).decode("sm9")
			if !errors.Is(err, wantErr) || !reflect.DeepEqual(got, want) {
				t.Fatalf("boundary %d: got %v and %d rows, expected %v and %d rows", i, err, len(got), wantErr, len(want))
			}
		}
	}
}

func TestReadCommentBlocks(t *testing.T) {
	data := []byte(commentReplayJSON(1500, 10, 112, "CJK"))
	want, err := bulkCommentRows(data, "sm9")
	if err != nil {
		t.Fatal(err)
	}
	for _, hint := range []int64{-1, 0, 4, int64(len(data)), int64(len(data) + 1), streamResponseLimit + 1} {
		blocks, err := readCommentBlocks(iotest.HalfReader(bytes.NewReader(data)), hint)
		if err != nil || !bytes.Equal(bytes.Join(blocks, nil), data) {
			t.Fatalf("length %d: %v", hint, err)
		}
		got, err := blocks.decode("sm9")
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("length %d yielded %v, %d rows", hint, err, len(got))
		}
		if hint == -1 && len(blocks) < 2 {
			t.Fatal("copied the whole unknown-length response")
		}
		if hint == int64(len(data)) && len(blocks) != 1 {
			t.Fatal("split a known-length response")
		}
		broken := io.MultiReader(bytes.NewReader(data), iotest.ErrReader(io.ErrUnexpectedEOF))
		if v, err := readCommentBlocks(broken, hint); err == nil || len(v) != 0 {
			t.Fatal("accepted a read failure")
		}
	}
	for _, s := range []string{strings.Repeat(" ", 200000), strings.Repeat(`\"`, 100000)} {
		blocks, err := readCommentBlocks(strings.NewReader(s), 0)
		if err != nil || len(blocks) != 1 || string(blocks[0]) != s {
			t.Fatal("large uninterrupted token did not use contiguous storage")
		}
	}
}

type observedCommentBody struct {
	io.Reader
	closed bool
}

func (b *observedCommentBody) Close() error { b.closed = true; return nil }

func TestNativeCommentRequestClosesAtReadFailure(t *testing.T) {
	for _, code := range []int{200, 404} {
		body := &observedCommentBody{Reader: io.MultiReader(strings.NewReader(commentReplayJSON(1200, 10, 50, "Unique")), iotest.ErrReader(io.ErrUnexpectedEOF))}
		w := replayCommentTransport(t, func(*http.Request) (*http.Response, error) {
			res := testResponse(code, "")
			res.Body = body
			res.ContentLength = -1
			return res, nil
		})
		if v, err := nativeComments(t.Context(), w); err == nil || v != nil || !body.closed {
			t.Fatalf("status %d, got %v, closed=%v", code, err, body.closed)
		}
	}
}
