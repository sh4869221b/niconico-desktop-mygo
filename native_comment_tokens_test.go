package main

import (
	"bytes"
	"encoding/json"
	"encoding/json/jsontext"
	"io"
	"reflect"
	"strings"
	"testing"

	"github.com/sh4869221b/niconico-mygo-shared/comment"
)

func FuzzNativeCommentRowTokens(f *testing.F) {
	for _, row := range []string{
		"null", "{}", "[]", "1", "false", `"text"`,
		`{"body":"a","vposMs":2,"commands":["ue"],"userId":"42"}`,
		`{"body":null,"vposMs":null,"commands":[null,"x"],"userId":{"arbitrary":true}}`,
		`{"B\u006fDY":"escaped","vpoſMs":3,"ignored":{"body":1}}`,
		`{"":1,"BodyText":false,"BoDy":"text","uſerId":"42","Commandſ":["184"],"VpoſMſ":29,"uid":"0"}`,
		`{"body":"A","Body":null,"vposMs":1,"vposMs":null,"commands":["red","ue"],"COMMANDS":[null],"commands":[null,null],"userId":"3","USERID":42}`,
		`{"body":"B","commands":["184"],"userId":"nvc:abc","userId":null}`,
		`{"vposMs":-9223372036854775808}`, `{"vposMs":9223372036854775808}`,
		`{"vposMs":1e1}`, `{"vposMs":1.0}`, `{"body":false,"body":"later"}`,
		`{"B\u006fDY":false}`, `{"commandS":{}}`, `{"commandS":[[null],"later"]}`,
		`{"body":"\ud800\udc00\udfff","userId":[]} `, "{\"body\":\"z\xff\xfe\"}",
		`{"body":"a","userId":true,"commands":[]} {}`, `{"body":"a",}`, `{"vposMs":`,
	} {
		f.Add([]byte(row))
	}
	f.Fuzz(func(t *testing.T, input []byte) {
		var reference timedComment
		wantErr := json.Unmarshal(input, &reference)
		for _, keep := range []bool{false, true} {
			d := jsontext.NewDecoder(bytes.NewBuffer(input), json.DefaultOptionsV1())
			var row timedComment
			threads := commentThreads{scope: scopeForVideo("sm9"), decoder: comment.Decoder{Mode: comment.Compatible}}
			err := threads.readCommentRow(d, &row, keep)
			_, end := d.ReadToken()
			if (err == nil && end == io.EOF) != (wantErr == nil) {
				t.Fatalf("keep=%v: ordinary=%v tokens=%v end=%v", keep, wantErr, err, end)
			}
			if keep && wantErr == nil && !reflect.DeepEqual(appendNativeComment(nil, row, "sm9"), appendNativeComment(nil, reference, "sm9")) {
				t.Fatalf("retained row differs from the ordinary decoder")
			}
		}
	})
}

func TestCommandBlocksPreserveRowsAndRepeatedFields(t *testing.T) {
	cases := []string{
		`"commands":["184"]`, `"commands":["red","ue","big","184"]`,
		`"commands":["1","2","3","4","5","6"]`, `"commands":[null]`,
		`"commands":[]`, `"commands":null`, `"other":42`,
		`"commands":["red","ue"],"COMMANDS":[null],"commands":[null,null]`,
		`"commands":["a","b"],"commands":null,"commands":[null,"c"]`,
		`"commands":["1","2","3"],"commands":[null,null,null,"4","5"]`,
	}
	var data strings.Builder
	data.WriteString(`[{"comments":[`)
	for i := range 600 {
		if i > 0 {
			data.WriteByte(',')
		}
		data.WriteString(`{"body":"text","userId":"42",` + cases[i%len(cases)] + "}")
	}
	data.WriteString(`]}]`)
	raw := largeCommentResponse(data.String(), 200)
	got, err := streamCommentRows(commentBlocks{raw}, "sm9")
	want, refErr := bulkCommentRows(raw, "sm9")
	if err != nil || refErr != nil || !reflect.DeepEqual(got, want) {
		t.Fatal("commands changed across blocks or repeated fields", err, refErr)
	}
	for i := range got {
		got[i].Commands = append(got[i].Commands, "new")
		want[i].Commands = append(want[i].Commands, "new")
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatal("appending to one row changed another")
	}
}
