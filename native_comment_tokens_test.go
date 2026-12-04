package main

import (
	"bytes"
	"encoding/json"
	"encoding/json/jsontext"
	"io"
	"reflect"
	"testing"
)

func FuzzNativeCommentRowTokens(f *testing.F) {
	for _, row := range []string{
		"null", "{}", "[]", "1", "false", `"text"`,
		`{"body":"a","vposMs":2,"commands":["ue"],"userId":"42"}`,
		`{"body":null,"vposMs":null,"commands":[null,"x"],"userId":{"arbitrary":true}}`,
		`{"B\u006fDY":"escaped","vpoſMs":3,"ignored":{"body":1}}`,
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
			err := readCommentRow(d, &row, keep, "sm9")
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
