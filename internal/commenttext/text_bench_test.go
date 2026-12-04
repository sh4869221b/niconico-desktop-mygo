package commenttext

import (
	"strings"
	"testing"
)

var benchTextLists, benchTextOverlays []string

func BenchmarkCommentText(b *testing.B) {
	for _, tc := range []struct{ name, body string }{
		{"short", "音楽に合わせて　コメントが流れる"},
		{"multiline", "  １行目\n　２行目\n  aa"},
		{"controls", "　歌詞\r\n  A\tB\x00"},
		{"long", strings.Repeat("界", 350)},
	} {
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				_ = Overlay(List(tc.body))
			}
		})
	}
}

func BenchmarkRetainCommentText(b *testing.B) {
	const comments = 10000
	for b.Loop() {
		benchTextLists, benchTextOverlays = make([]string, comments), make([]string, comments)
		for i := range benchTextLists {
			body := strings.Clone("音楽に合わせて　コメントが流れる")
			benchTextLists[i] = List(body)
			benchTextOverlays[i] = Overlay(benchTextLists[i])
		}
	}
	benchTextLists, benchTextOverlays = nil, nil
}
